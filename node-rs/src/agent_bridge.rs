//! Private Unix socket boundary for the Go Node agent. QUIC frames stay in Quinn.
use crate::{endpoint, identity::decode_public};
use anyhow::{anyhow, ensure, Result};
use base64::{engine::general_purpose::STANDARD, Engine};
use bytes::Bytes;
use quinn::{Connection, Endpoint, RecvStream, SendDatagramError, SendStream};
use rustls::pki_types::{CertificateDer, PrivatePkcs8KeyDer};
use serde::{Deserialize, Serialize};
use std::{
    collections::HashMap,
    io::Read,
    net::SocketAddr,
    path::Path,
    sync::{
        atomic::{AtomicU64, Ordering::Relaxed},
        Arc, Mutex,
    },
    time::Duration,
};
use tokio::{
    io::{self, AsyncReadExt, AsyncWriteExt},
    net::{UnixListener, UnixStream},
    sync::{mpsc, oneshot, Semaphore},
    time::timeout,
};

const TIMEOUT: Duration = Duration::from_secs(10);
const MAX_CONTROL: usize = 16 * 1024;

#[derive(Deserialize)]
#[serde(tag = "op", rename_all = "snake_case")]
enum Command {
    Listen {
        addr: SocketAddr,
        cert: String,
        key: String,
        capacity: usize,
    },
    Dial {
        addr: String,
        peer: String,
    },
    Watch {
        id: u64,
    },
    Open {
        id: u64,
    },
    Accept {
        id: u64,
    },
    Reset {
        id: u64,
    },
    SendDatagrams {
        id: u64,
    },
    ReceiveDatagrams {
        id: u64,
    },
}

#[derive(Serialize, Default)]
struct Reply {
    code: u8,
    id: u64,
    local: Option<SocketAddr>,
    remote: Option<SocketAddr>,
    datagrams: bool,
}

#[derive(Default)]
struct State {
    next: AtomicU64,
    connections: Mutex<HashMap<u64, Connection>>,
    streams: Mutex<HashMap<u64, oneshot::Sender<()>>>,
}

impl State {
    fn id(&self) -> u64 {
        self.next.fetch_add(1, Relaxed) + 1
    }

    fn add(self: &Arc<Self>, conn: Connection, local: SocketAddr) -> Reply {
        let id = self.id();
        let reply = Reply {
            id,
            local: Some(local),
            remote: Some(conn.remote_address()),
            datagrams: conn.max_datagram_size().is_some(),
            ..Default::default()
        };
        self.connections.lock().unwrap().insert(id, conn.clone());
        let state = self.clone();
        tokio::spawn(async move {
            conn.closed().await;
            state.connections.lock().unwrap().remove(&id);
        });
        reply
    }

    fn conn(&self, id: u64) -> Result<Connection> {
        self.connections
            .lock()
            .unwrap()
            .get(&id)
            .cloned()
            .ok_or_else(|| anyhow!("unknown QUIC connection"))
    }
}

async fn read_command(socket: &mut UnixStream) -> Result<Command> {
    let length = socket.read_u32().await? as usize;
    ensure!(length <= MAX_CONTROL, "excessive bridge command");
    let mut data = vec![0; length];
    socket.read_exact(&mut data).await?;
    Ok(serde_json::from_slice(&data)?)
}

async fn reply(socket: &mut UnixStream, value: Reply) -> Result<()> {
    let data = serde_json::to_vec(&value)?;
    socket.write_u32(data.len() as u32).await?;
    socket.write_all(&data).await?;
    Ok(())
}

async fn watch(socket: &mut UnixStream, conn: &Connection) {
    tokio::select! {
        _ = socket.read_u8() => { conn.close(0u32.into(), b"agent closed session"); }
        _ = conn.closed() => {}
    }
}

async fn listen(
    state: &Arc<State>,
    mut socket: UnixStream,
    endpoint: Endpoint,
    capacity: usize,
) -> Result<()> {
    let local = endpoint.local_addr()?;
    reply(
        &mut socket,
        Reply {
            local: Some(local),
            ..Default::default()
        },
    )
    .await?;
    let capacity = Arc::new(Semaphore::new(capacity));
    let (ready, mut accepted) = mpsc::channel(32);
    let result = async {
        loop {
            tokio::select! {
                _ = socket.read_u8() => return Ok(()),
                event = endpoint.accept() => {
                    let Some(event) = event else { return Ok(()) };
                    let Ok(permit) = capacity.clone().try_acquire_owned() else {
                        event.refuse();
                        continue;
                    };
                    let ready = ready.clone();
                    tokio::spawn(async move {
                        if let Ok(Ok(conn)) = timeout(TIMEOUT, event).await {
                            let _ = ready.send((conn, permit)).await;
                        }
                    });
                }
                Some((conn, permit)) = accepted.recv() => {
                    let info = state.add(conn.clone(), local);
                    tokio::spawn(async move { conn.closed().await; drop(permit); });
                    timeout(TIMEOUT, reply(&mut socket, info)).await??;
                }
            }
        }
    }
    .await;
    endpoint.close(0u32.into(), b"agent closed listener");
    result
}

async fn stream(
    state: &State,
    mut local: UnixStream,
    conn: Connection,
    outgoing: bool,
) -> Result<()> {
    let opening = async {
        if outgoing {
            conn.open_bi().await
        } else {
            conn.accept_bi().await
        }
    };
    let (send, recv) = tokio::select! {
        _ = local.read_u8() => return Ok(()),
        result = opening => result?,
    };
    let id = state.id();
    let (abort, cancelled) = oneshot::channel();
    state.streams.lock().unwrap().insert(id, abort);
    let mut stream = io::join(recv, send);
    let result = async {
        reply(&mut local, Reply { id, ..Default::default() }).await?;
        tokio::select! {
            result = io::copy_bidirectional(&mut local, &mut stream) => result.map(|_| ()).map_err(Into::into),
            _ = cancelled => Err(anyhow!("agent retired stream")),
        }
    }.await;
    state.streams.lock().unwrap().remove(&id);
    if result.is_err() {
        let (mut recv, mut send): (RecvStream, SendStream) = stream.into_inner();
        let _ = recv.stop(0u32.into());
        let _ = send.reset(0u32.into());
    }
    result
}

async fn send_datagrams(mut socket: UnixStream, conn: Connection) -> Result<()> {
    reply(&mut socket, Reply::default()).await?;
    loop {
        let length = socket.read_u16().await? as usize;
        let mut data = vec![0; length];
        socket.read_exact(&mut data).await?;
        let status = match conn.send_datagram_wait(Bytes::from(data)).await {
            Ok(()) => 0,
            Err(
                SendDatagramError::TooLarge
                | SendDatagramError::UnsupportedByPeer
                | SendDatagramError::Disabled,
            ) => 1,
            Err(error) => return Err(error.into()),
        };
        socket.write_u8(status).await?;
    }
}

async fn receive_datagrams(mut socket: UnixStream, conn: Connection) -> Result<()> {
    reply(&mut socket, Reply::default()).await?;
    let (mut read, mut write) = socket.split();
    let receive = async {
        loop {
            let data = conn.read_datagram().await?;
            write.write_u16(data.len().try_into()?).await?;
            write.write_all(&data).await?;
        }
    };
    tokio::select! {
        _ = read.read_u8() => Ok(()),
        result = receive => result,
    }
}

async fn handle(state: Arc<State>, mut socket: UnixStream) -> Result<()> {
    match timeout(TIMEOUT, read_command(&mut socket)).await?? {
        Command::Listen {
            addr,
            cert,
            key,
            capacity,
        } => {
            ensure!((1..=4096).contains(&capacity), "invalid listener capacity");
            let endpoint = endpoint::server(
                addr,
                CertificateDer::from(STANDARD.decode(cert)?),
                PrivatePkcs8KeyDer::from(STANDARD.decode(key)?),
            )?;
            listen(&state, socket, endpoint, capacity).await
        }
        Command::Dial { addr, peer } => {
            let remote = timeout(TIMEOUT, tokio::net::lookup_host(addr))
                .await??
                .next()
                .ok_or_else(|| anyhow!("no QUIC endpoint"))?;
            let bind = if remote.is_ipv4() {
                "0.0.0.0:0"
            } else {
                "[::]:0"
            };
            let endpoint = endpoint::ingress(bind.parse()?, decode_public(&peer)?)?;
            let conn = tokio::select! {
                _ = socket.read_u8() => return Ok(()),
                result = timeout(TIMEOUT, endpoint.connect(remote, "hyperrelay-node")?) => result??,
            };
            let info = state.add(conn.clone(), endpoint.local_addr()?);
            if let Err(error) = reply(&mut socket, info).await {
                conn.close(0u32.into(), b"agent dial cancelled");
                return Err(error);
            }
            watch(&mut socket, &conn).await;
            Ok(())
        }
        Command::Watch { id } => {
            let conn = state.conn(id)?;
            if let Err(error) = reply(&mut socket, Reply::default()).await {
                conn.close(0u32.into(), b"agent watch cancelled");
                return Err(error);
            }
            watch(&mut socket, &conn).await;
            Ok(())
        }
        Command::Open { id } => stream(&state, socket, state.conn(id)?, true).await,
        Command::Accept { id } => stream(&state, socket, state.conn(id)?, false).await,
        Command::Reset { id } => {
            if let Some(abort) = state.streams.lock().unwrap().remove(&id) {
                let _ = abort.send(());
            }
            reply(&mut socket, Reply::default()).await
        }
        Command::SendDatagrams { id } => send_datagrams(socket, state.conn(id)?).await,
        Command::ReceiveDatagrams { id } => receive_datagrams(socket, state.conn(id)?).await,
    }
}

pub async fn run(path: &Path) -> Result<()> {
    use std::os::unix::fs::PermissionsExt;
    let listener = UnixListener::bind(path)?;
    std::fs::set_permissions(path, std::fs::Permissions::from_mode(0o600))?;
    let (stop, mut stopped) = oneshot::channel();
    std::thread::spawn(move || {
        let _ = std::io::stdin().read(&mut [0]);
        let _ = stop.send(());
    });
    let state = Arc::new(State::default());
    loop {
        tokio::select! {
            result = listener.accept() => {
                let (socket, _) = result?;
                let state = state.clone();
                tokio::spawn(async move { let _ = handle(state, socket).await; });
            }
            _ = &mut stopped => return Ok(()),
        }
    }
}
