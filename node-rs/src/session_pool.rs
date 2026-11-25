use crate::{endpoint, identity::PublicKey, udp::Session};
use anyhow::{anyhow, Context, Result};
use quinn::{Connection, Endpoint, RecvStream, SendStream};
use std::{
    net::SocketAddr,
    sync::{
        atomic::{AtomicUsize, Ordering},
        Arc,
    },
    time::Duration,
};
use tokio::{
    sync::{watch, OwnedSemaphorePermit, Semaphore},
    task::JoinSet,
    time::{sleep, timeout},
};

pub const ESTABLISH: Duration = Duration::from_secs(10);
pub const SESSIONS: usize = 4;
pub const STREAMS_PER_SESSION: u32 = 100;

struct LiveSession {
    session: Arc<Session>,
    streams: Arc<Semaphore>,
}

type Slots = [Option<LiveSession>; SESSIONS];

pub struct SessionPool {
    slots: watch::Receiver<Slots>,
    next: AtomicUsize,
}

impl SessionPool {
    pub async fn warm(remote: SocketAddr, peer: PublicKey) -> Result<(Self, JoinSet<()>)> {
        let bind = if remote.is_ipv4() {
            "0.0.0.0:0"
        } else {
            "[::]:0"
        }
        .parse()?;
        let (updates, mut slots) = watch::channel(std::array::from_fn(|_| None));
        let mut workers = JoinSet::new();
        for index in 0..SESSIONS {
            let endpoint = endpoint::ingress(bind, peer)?;
            workers.spawn(maintain_slot(index, endpoint, remote, updates.clone()));
        }
        drop(updates);
        timeout(
            ESTABLISH,
            slots.wait_for(|slots| slots.iter().all(Option::is_some)),
        )
        .await
        .context("QUIC pool warmup timed out")??;
        Ok((
            Self {
                slots,
                next: AtomicUsize::new(0),
            },
            workers,
        ))
    }

    // A permit belongs to this connection generation and is held through relay completion.
    pub async fn open(
        &self,
    ) -> Result<(Arc<Session>, SendStream, RecvStream, OwnedSemaphorePermit)> {
        let mut slots = self.slots.clone();
        let start = self.next.fetch_add(1, Ordering::Relaxed) % SESSIONS;
        loop {
            let (lease, usable) = {
                let current = slots.borrow_and_update();
                let mut usable = false;
                let lease = (0..SESSIONS)
                    .filter_map(|offset| current[(start + offset) % SESSIONS].as_ref())
                    .filter(|slot| slot.session.conn.close_reason().is_none())
                    .find_map(|slot| {
                        usable = true;
                        let permit = slot.streams.clone().try_acquire_owned().ok()?;
                        Some((slot.session.clone(), permit))
                    });
                (lease, usable)
            };
            if let Some((session, permit)) = lease {
                match session.conn.open_bi().await {
                    Ok((send, recv)) => return Ok((session, send, recv, permit)),
                    Err(_) => continue,
                }
            }
            if usable {
                return Err(anyhow!("QUIC pool stream limit reached"));
            }
            slots.changed().await.context("QUIC pool stopped")?;
        }
    }
}

async fn maintain_slot(
    index: usize,
    endpoint: Endpoint,
    remote: SocketAddr,
    updates: watch::Sender<Slots>,
) {
    let mut delay = Duration::from_millis(200);
    loop {
        if let Ok(conn) = dial(&endpoint, remote).await {
            let session = Arc::new(Session::new(conn));
            updates.send_modify(|slots| {
                slots[index] = Some(LiveSession {
                    session: session.clone(),
                    streams: Arc::new(Semaphore::new(STREAMS_PER_SESSION as usize)),
                });
            });
            session.receive().await;
            let cause = session.conn.closed().await;
            updates.send_modify(|slots| slots[index] = None);
            eprintln!("QUIC slot {index} closed: {cause}");
            delay = Duration::from_millis(200);
        }
        sleep(delay).await;
        delay = (delay * 2).min(Duration::from_secs(2));
    }
}

async fn dial(endpoint: &Endpoint, remote: SocketAddr) -> Result<Connection> {
    Ok(timeout(ESTABLISH, endpoint.connect(remote, "hyperrelay-node")?).await??)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::identity::Identity;
    use ring::{
        rand::SystemRandom,
        signature::{Ed25519KeyPair, KeyPair},
    };
    use std::collections::HashSet;

    #[tokio::test]
    async fn pool_reconnects_each_slot_and_rejects_saturation() -> Result<()> {
        let key = Ed25519KeyPair::generate_pkcs8(&SystemRandom::new()).unwrap();
        let signer = Ed25519KeyPair::from_pkcs8(key.as_ref()).unwrap();
        let peer = signer.public_key().as_ref().try_into()?;
        let server = endpoint::egress(
            "127.0.0.1:0".parse()?,
            &Identity {
                signer,
                der: key.as_ref().to_vec(),
            },
        )?;
        let server_copy = server.clone();
        let _accepting = tokio::spawn(async move {
            while let Some(incoming) = server_copy.accept().await {
                tokio::spawn(async move {
                    if let Ok(conn) = incoming.await {
                        conn.closed().await;
                    }
                });
            }
        });
        let (pool, _workers) = SessionPool::warm(server.local_addr()?, peer).await?;
        let mut slots = pool.slots.clone();
        let old = slots
            .borrow()
            .iter()
            .flatten()
            .map(|slot| slot.session.conn.clone())
            .collect::<Vec<_>>();
        let permits = {
            let current = slots.borrow();
            current
                .iter()
                .flatten()
                .map(|slot| {
                    slot.streams
                        .clone()
                        .try_acquire_many_owned(STREAMS_PER_SESSION)
                        .unwrap()
                })
                .collect::<Vec<_>>()
        };
        let Err(err) = pool.open().await else {
            panic!("saturated slots accepted another stream");
        };
        assert_eq!(err.to_string(), "QUIC pool stream limit reached");
        drop(permits);
        drop(pool.open().await?);
        for conn in &old {
            conn.close(0u32.into(), b"test disconnect");
        }
        let old_ids = old
            .iter()
            .map(Connection::stable_id)
            .collect::<HashSet<_>>();
        timeout(
            Duration::from_secs(5),
            slots.wait_for(|current| {
                current.iter().all(|slot| {
                    slot.as_ref()
                        .is_some_and(|slot| !old_ids.contains(&slot.session.conn.stable_id()))
                })
            }),
        )
        .await??;
        drop(pool.open().await?);
        server.close(0u32.into(), b"test finished");
        Ok(())
    }
}
