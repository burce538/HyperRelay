//! QUIC packet modes shared with pkg/tunnel. A bidirectional stream owns each UDP association.
use crate::{
    auth::{self, Request, Route},
    session_pool::{SessionPool, ESTABLISH, SESSIONS, STREAMS_PER_SESSION},
    udp_receive::Receiver,
};
use anyhow::{anyhow, ensure, Context, Result};
use bytes::{Bytes, BytesMut};
use quinn::{Connection, ReadExactError, RecvStream, SendDatagramError, SendStream};
use std::{
    collections::{hash_map::Entry, HashMap},
    net::SocketAddr,
    sync::{
        atomic::{AtomicBool, AtomicU32, AtomicU64, Ordering::Relaxed},
        Arc, Mutex,
    },
    time::Duration,
};
use tokio::{
    io,
    net::UdpSocket,
    sync::{mpsc, OwnedSemaphorePermit, Semaphore},
    task::JoinSet,
    time::{interval, timeout, timeout_at, Instant},
};

const ASSOCIATIONS: usize = SESSIONS * STREAMS_PER_SESSION as usize;
const QUEUE_PACKETS: usize = 16;
const MAX_PACKET: usize = u16::MAX as usize;
const PREFIX: usize = 4;
const QUEUE_BYTES: usize = 8 * 1024 * 1024;
const IDLE: Duration = Duration::from_secs(60);
const QUEUE_AGE: Duration = Duration::from_millis(250);
static NATIVE_SENT: AtomicU64 = AtomicU64::new(0);
static FRAMED_SENT: AtomicU64 = AtomicU64::new(0);
static ADMISSION_DROPS: AtomicU64 = AtomicU64::new(0);
static CHANNEL_DROPS: AtomicU64 = AtomicU64::new(0);
static AGE_DROPS: AtomicU64 = AtomicU64::new(0);
static RAW_READS: AtomicU64 = AtomicU64::new(0);
static RAW_PACKETS: AtomicU64 = AtomicU64::new(0);

pub fn observe() {
    if std::env::var("NYANPASS_UDP_STATS").as_deref() != Ok("1") {
        return;
    }
    tokio::spawn(async {
        let mut ticks = interval(Duration::from_secs(1));
        loop {
            ticks.tick().await;
            eprintln!(
                "udp-stats native={} framed={} admission_drops={} channel_drops={} age_drops={} raw_reads={} raw_packets={}",
                NATIVE_SENT.load(Relaxed),
                FRAMED_SENT.load(Relaxed),
                ADMISSION_DROPS.load(Relaxed),
                CHANNEL_DROPS.load(Relaxed),
                AGE_DROPS.load(Relaxed),
                RAW_READS.load(Relaxed),
                RAW_PACKETS.load(Relaxed),
            );
        }
    });
}

pub struct Session {
    pub conn: Connection,
    channels: Mutex<HashMap<u32, mpsc::Sender<Bytes>>>,
    next_channel: AtomicU32,
}

impl Session {
    pub fn new(conn: Connection) -> Self {
        Self {
            conn,
            channels: Mutex::new(HashMap::new()),
            next_channel: AtomicU32::new(0),
        }
    }

    pub async fn receive(&self) {
        if std::env::var("NYANPASS_QUIC_STATS").as_deref() == Ok("1") {
            tokio::select! {
                _ = self.receive_datagrams() => {},
                _ = crate::endpoint::observe_connection(&self.conn) => {},
            }
        } else {
            self.receive_datagrams().await;
        }
    }

    async fn receive_datagrams(&self) {
        while let Ok(packet) = self.conn.read_datagram().await {
            let Some(prefix) = packet.get(..PREFIX) else {
                continue;
            };
            let channel = u32::from_be_bytes(prefix.try_into().expect("prefix size"));
            if let Some(queue) = self.channels.lock().unwrap().get(&channel) {
                if queue.try_send(packet.slice(PREFIX..)).is_err() {
                    CHANNEL_DROPS.fetch_add(1, Relaxed);
                }
            }
        }
    }

    fn request(&self, auto: bool) -> Result<Request> {
        if !auto
            || !self
                .conn
                .max_datagram_size()
                .is_some_and(|size| size >= PREFIX)
        {
            return Ok(auth::FRAMED);
        }
        let last = self
            .next_channel
            .try_update(Relaxed, Relaxed, |id| id.checked_add(1))
            .map_err(|_| anyhow!("UDP channel identifiers exhausted"))?;
        Ok(Request {
            mode: 2,
            channel: last + 1,
        })
    }

    fn register(&self, request: Request) -> Result<Option<Channel<'_>>> {
        if request.mode != 2 {
            return Ok(None);
        }
        let mut channels = self.channels.lock().unwrap();
        let Entry::Vacant(entry) = channels.entry(request.channel) else {
            return Err(anyhow!("duplicate UDP channel"));
        };
        let (tx, rx) = mpsc::channel(QUEUE_PACKETS);
        entry.insert(tx);
        Ok(Some(Channel {
            session: self,
            id: request.channel,
            rx,
        }))
    }
}

struct Channel<'a> {
    session: &'a Session,
    id: u32,
    rx: mpsc::Receiver<Bytes>,
}

type QueuedPacket = (BytesMut, OwnedSemaphorePermit, Instant);

impl Drop for Channel<'_> {
    fn drop(&mut self) {
        self.session.channels.lock().unwrap().remove(&self.id);
    }
}

fn queued_packet(payload: &[u8]) -> BytesMut {
    let mut packet = BytesMut::with_capacity(PREFIX + payload.len());
    packet.extend_from_slice(&[0; PREFIX]);
    packet.extend_from_slice(payload);
    packet
}

fn native_fits(session: &Session, request: Request, len: usize) -> bool {
    request.mode == 2
        && session
            .conn
            .max_datagram_size()
            .is_some_and(|size| len + PREFIX <= size)
}

// A successful enqueue owns the original buffer. Only a size/capability change can fall back.
async fn send_packet(
    session: &Session,
    request: Request,
    stream: &mut SendStream,
    mut packet: BytesMut,
    deadline: Instant,
) -> Result<()> {
    if Instant::now() >= deadline {
        AGE_DROPS.fetch_add(1, Relaxed);
        return Ok(());
    }
    if native_fits(session, request, packet.len() - PREFIX) {
        packet[..PREFIX].copy_from_slice(&request.channel.to_be_bytes());
        let packet = packet.freeze();
        match timeout_at(deadline, session.conn.send_datagram_wait(packet.clone())).await {
            Ok(Ok(())) => {
                NATIVE_SENT.fetch_add(1, Relaxed);
                return Ok(());
            }
            Ok(Err(
                SendDatagramError::TooLarge
                | SendDatagramError::UnsupportedByPeer
                | SendDatagramError::Disabled,
            )) => {
                return write_frame(stream, &packet[PREFIX..]).await;
            }
            Ok(Err(error)) => return Err(error.into()),
            Err(_) => {
                AGE_DROPS.fetch_add(1, Relaxed);
                return Ok(());
            }
        }
    }
    write_frame(stream, &packet[PREFIX..]).await
}

async fn write_frame(stream: &mut SendStream, payload: &[u8]) -> Result<()> {
    stream
        .write_all(&(payload.len() as u16).to_be_bytes())
        .await?;
    stream.write_all(payload).await?;
    FRAMED_SENT.fetch_add(1, Relaxed);
    Ok(())
}

#[derive(Clone, Copy)]
struct Local<'a> {
    socket: &'a UdpSocket,
    peer: Option<SocketAddr>,
}

impl Local<'_> {
    async fn send(self, packet: &[u8]) -> Result<()> {
        let n = match self.peer {
            Some(peer) => self.socket.send_to(packet, peer).await?,
            None => self.socket.send(packet).await?,
        };
        ensure!(n == packet.len(), "short UDP send");
        Ok(())
    }
}

async fn read_frames(
    stream: &mut RecvStream,
    local: Local<'_>,
    activity: &AtomicBool,
) -> Result<()> {
    // Most packets use native DATAGRAM. Grow only when a framed packet actually arrives.
    let mut payload = Vec::new();
    loop {
        let mut header = [0; 2];
        match stream.read_exact(&mut header).await {
            Ok(()) => {}
            Err(ReadExactError::FinishedEarly(0)) => return Ok(()),
            Err(e) => return Err(e.into()),
        }
        let len = usize::from(u16::from_be_bytes(header));
        payload.resize(len, 0);
        stream.read_exact(&mut payload).await?;
        local.send(&payload).await?;
        activity.store(true, Relaxed);
    }
}

async fn read_native(
    channel: Option<&mut Channel<'_>>,
    local: Local<'_>,
    activity: &AtomicBool,
) -> Result<()> {
    let Some(channel) = channel else {
        return std::future::pending().await;
    };
    while let Some(packet) = channel.rx.recv().await {
        local.send(&packet).await?;
        activity.store(true, Relaxed);
    }
    Ok(())
}

async fn expire(activity: &AtomicBool) {
    let mut last = Instant::now();
    let mut ticks = interval(Duration::from_secs(5));
    loop {
        ticks.tick().await;
        if activity.swap(false, Relaxed) {
            last = Instant::now();
        } else if last.elapsed() >= IDLE {
            return;
        }
    }
}

async fn relay(
    session: &Session,
    request: Request,
    mut streams: (SendStream, RecvStream),
    mut channel: Option<Channel<'_>>,
    local: Local<'_>,
    mut packets: Option<mpsc::Receiver<QueuedPacket>>,
) -> Result<()> {
    let activity = AtomicBool::new(true);
    let (send, recv) = &mut streams;
    let outgoing = async {
        if let Some(queue) = &mut packets {
            while let Some((packet, _bytes, deadline)) = queue.recv().await {
                send_packet(session, request, send, packet, deadline).await?;
                activity.store(true, Relaxed);
            }
            return Ok(());
        }
        let mut buffer = vec![0; MAX_PACKET];
        loop {
            let n = local.socket.recv(&mut buffer).await?;
            let payload = &buffer[..n];
            if native_fits(session, request, n) {
                send_packet(
                    session,
                    request,
                    send,
                    queued_packet(payload),
                    Instant::now() + QUEUE_AGE,
                )
                .await?;
            } else {
                write_frame(send, payload).await?;
            }
            activity.store(true, Relaxed);
        }
    };
    let result = tokio::select! {
        r = outgoing => r,
        r = read_frames(recv, local, &activity) => r,
        r = read_native(channel.as_mut(), local, &activity) => r,
        _ = expire(&activity) => Ok(()),
    };
    let _ = send.reset(0u32.into());
    let _ = recv.stop(0u32.into());
    result
}

pub async fn egress(
    session: &Session,
    request: Request,
    send: SendStream,
    recv: RecvStream,
    target: SocketAddr,
) -> Result<()> {
    let mut send = send;
    let Some((socket, channel)) = timeout(ESTABLISH, async {
        let wildcard = if target.is_ipv4() {
            "0.0.0.0:0"
        } else {
            "[::]:0"
        };
        let socket = match UdpSocket::bind(wildcard).await {
            Ok(socket) => socket,
            Err(_) => {
                send.write_all(&[1]).await?;
                return Ok(None);
            }
        };
        if socket.connect(target).await.is_err() {
            send.write_all(&[1]).await?;
            return Ok(None);
        }
        let channel = match session.register(request) {
            Ok(channel) => channel,
            Err(_) => {
                send.write_all(&[2]).await?;
                return Ok(None);
            }
        };
        send.write_all(&[0]).await?;
        Ok::<_, anyhow::Error>(Some((socket, channel)))
    })
    .await
    .context("UDP target establishment timed out")??
    else {
        return Ok(());
    };
    relay(
        session,
        request,
        (send, recv),
        channel,
        Local {
            socket: &socket,
            peer: None,
        },
        None,
    )
    .await
}

async fn associate(
    pool: &SessionPool,
    route: &Route,
    auto: bool,
    local: Local<'_>,
    packets: mpsc::Receiver<QueuedPacket>,
) -> Result<()> {
    let (session, send, recv, _permit) = timeout(ESTABLISH, pool.open()).await??;
    let request = session.request(auto)?;
    let channel = session.register(request)?;
    let mut stream = io::join(recv, send);
    timeout(ESTABLISH, auth::request(&mut stream, route, request)).await??;
    let (recv, send) = stream.into_inner();
    relay(
        &session,
        request,
        (send, recv),
        channel,
        local,
        Some(packets),
    )
    .await
}

pub async fn ingress(bind: SocketAddr, remote: SocketAddr, route: Route, auto: bool) -> Result<()> {
    let mut receiver = Receiver::from_env()?;
    let socket = std::net::UdpSocket::bind(bind)?;
    let buffers = socket2::SockRef::from(&socket);
    // Match the Go UDP listener and absorb bursts of full-size datagrams before scheduling.
    let _ = buffers.set_recv_buffer_size(16 * 1024 * 1024);
    let _ = buffers.set_send_buffer_size(16 * 1024 * 1024);
    socket.set_nonblocking(true)?;
    let socket = Arc::new(UdpSocket::from_std(socket)?);
    let (pool, _workers) = SessionPool::warm(remote, route.peer).await?;
    let pool = Arc::new(pool);
    let mut sources = HashMap::<SocketAddr, mpsc::Sender<QueuedPacket>>::new();
    let queued_bytes = Arc::new(Semaphore::new(QUEUE_BYTES));
    let mut workers = JoinSet::new();
    println!("ready {}", socket.local_addr()?);
    loop {
        tokio::select! {
            completed = workers.join_next(), if !workers.is_empty() => {
                let peer: SocketAddr = completed.expect("nonempty worker set")?;
                if sources.get(&peer).is_some_and(mpsc::Sender::is_closed) {
                    sources.remove(&peer);
                }
            }
            incoming = receiver.receive(&socket) => {
                let count = incoming?;
                RAW_READS.fetch_add(1, Relaxed);
                RAW_PACKETS.fetch_add(count as u64, Relaxed);
                let deadline = Instant::now() + QUEUE_AGE;
                for packet in receiver.packets(count) {
                    let Some((peer, data)) = packet else {
                        ADMISSION_DROPS.fetch_add(1, Relaxed);
                        continue;
                    };
                    if sources.get(&peer).is_some_and(mpsc::Sender::is_closed) {
                        sources.remove(&peer);
                    }
                    if !sources.contains_key(&peer) && workers.len() < ASSOCIATIONS {
                        let (tx, rx) = mpsc::channel(QUEUE_PACKETS);
                        sources.insert(peer, tx);
                        let (pool, route, socket) = (pool.clone(), route.clone(), socket.clone());
                        workers.spawn(async move {
                            let local = Local { socket: &socket, peer: Some(peer) };
                            if let Err(e) = associate(&pool, &route, auto, local, rx).await {
                                eprintln!("UDP ingress: {e}");
                            }
                            peer
                        });
                    }
                    if let Some(queue) = sources.get(&peer) {
                        if let Ok(slot) = queue.try_reserve() {
                            if let Ok(bytes) = queued_bytes.clone().try_acquire_many_owned((data.len() + PREFIX) as u32) {
                                slot.send((queued_packet(data), bytes, deadline));
                                continue;
                            }
                        }
                    }
                    ADMISSION_DROPS.fetch_add(1, Relaxed);
                }
            }
        }
    }
}
