use crate::{
    auth::{self, Route},
    endpoint,
    session_pool::{SessionPool, ESTABLISH, SESSIONS, STREAMS_PER_SESSION},
    udp,
};
use anyhow::{bail, Context, Result};
use bytes::{Bytes, BytesMut};
use quinn::{Connection, RecvStream, SendStream};
use std::{io::IoSlice, net::SocketAddr, sync::Arc};
use tokio::{
    io::{self, AsyncReadExt, AsyncWriteExt},
    net::{TcpListener, TcpStream},
    sync::Semaphore,
    time::timeout,
};

const STREAM_LIMIT: usize = SESSIONS * STREAMS_PER_SESSION as usize;
const SESSION_LIMIT: usize = 64;
type Stream = io::Join<RecvStream, SendStream>;
const BUFFERED_COPY_SIZE: usize = 8 * 1024;
const LARGE_SEND_COPY_SIZE: usize = 32 * 1024;

#[derive(Clone, Copy)]
enum CopyMode {
    Buffered,
    Buffered32k,
    Chunks,
    SendChunks,
}

impl CopyMode {
    fn from_env() -> Result<Self> {
        match std::env::var("NYANPASS_TCP_COPY").as_deref() {
            Ok("buffered") | Err(std::env::VarError::NotPresent) => Ok(Self::Buffered),
            Ok("buffered-32k") => Ok(Self::Buffered32k),
            Ok("chunks") => Ok(Self::Chunks),
            Ok("send-chunks") => Ok(Self::SendChunks),
            _ => bail!("NYANPASS_TCP_COPY must be buffered, buffered-32k, chunks or send-chunks"),
        }
    }
}

async fn write_chunks(
    socket: &mut (impl io::AsyncWrite + Unpin),
    receive: &mut RecvStream,
) -> Result<()> {
    let mut chunks: [Bytes; 16] = std::array::from_fn(|_| Bytes::new());
    while let Some(count) = receive.read_chunks(&mut chunks).await? {
        let mut entries = std::array::from_fn::<_, 16, _>(|i| IoSlice::new(&chunks[i]));
        let mut pending = &mut entries[..count];
        while !pending.is_empty() {
            let written = socket.write_vectored(pending).await?;
            if written == 0 {
                return Err(std::io::Error::from(std::io::ErrorKind::WriteZero).into());
            }
            IoSlice::advance_slices(&mut pending, written);
        }
        chunks[..count].fill_with(Bytes::new);
    }
    socket.shutdown().await?;
    Ok(())
}

async fn send_chunks(
    socket: &mut (impl io::AsyncRead + Unpin),
    send: &mut SendStream,
) -> Result<()> {
    let mut buffer = BytesMut::with_capacity(LARGE_SEND_COPY_SIZE);
    loop {
        buffer.reserve(LARGE_SEND_COPY_SIZE);
        // Limit reads even when the allocator rounded the reservation up.
        if socket
            .take(LARGE_SEND_COPY_SIZE as u64)
            .read_buf(&mut buffer)
            .await?
            == 0
        {
            return Ok(());
        }
        send.write_chunk(buffer.split().freeze()).await?;
    }
}

async fn relay_chunks(
    socket: &mut TcpStream,
    receive: &mut RecvStream,
    send: &mut SendStream,
    mode: CopyMode,
) -> Result<()> {
    let (mut read, mut write) = socket.split();
    tokio::try_join!(
        async {
            if matches!(mode, CopyMode::SendChunks) {
                send_chunks(&mut read, send).await?;
            } else {
                io::copy(&mut read, send).await?;
            }
            send.finish()?;
            Ok::<_, anyhow::Error>(())
        },
        async {
            if matches!(mode, CopyMode::Chunks) {
                write_chunks(&mut write, receive).await?;
            } else {
                io::copy(receive, &mut write).await?;
                write.shutdown().await?;
            }
            Ok::<_, anyhow::Error>(())
        },
    )?;
    Ok(())
}

async fn relay(mut socket: TcpStream, stream: Stream, mode: CopyMode) -> Result<()> {
    let (outcome, mut receive, mut send) = match mode {
        CopyMode::Buffered | CopyMode::Buffered32k => {
            let mut stream = stream;
            let send_size = if matches!(mode, CopyMode::Buffered32k) {
                LARGE_SEND_COPY_SIZE
            } else {
                BUFFERED_COPY_SIZE
            };
            let outcome = io::copy_bidirectional_with_sizes(
                &mut socket,
                &mut stream,
                send_size,
                BUFFERED_COPY_SIZE,
            )
            .await
            .map(|_| ())
            .map_err(Into::into);
            let (receive, send) = stream.into_inner();
            (outcome, receive, send)
        }
        CopyMode::Chunks | CopyMode::SendChunks => {
            let (mut receive, mut send) = stream.into_inner();
            let outcome = relay_chunks(&mut socket, &mut receive, &mut send, mode).await;
            (outcome, receive, send)
        }
    };
    if outcome.is_err() {
        let _ = receive.stop(0u32.into());
        let _ = send.reset(0u32.into());
    }
    outcome
}

async fn ingress_stream(
    socket: TcpStream,
    pool: Arc<SessionPool>,
    route: Route,
    mode: CopyMode,
) -> Result<()> {
    socket.set_nodelay(true)?;
    let (stream, _permit) = timeout(ESTABLISH, async {
        let (_, send, recv, permit) = pool.open().await?;
        let mut stream = io::join(recv, send);
        auth::request(&mut stream, &route, auth::TCP).await?;
        Ok::<_, anyhow::Error>((stream, permit))
    })
    .await
    .context("ingress establishment timed out")??;
    relay(socket, stream, mode).await
}

pub async fn ingress(bind: SocketAddr, remote: SocketAddr, route: Route) -> Result<()> {
    let mode = CopyMode::from_env()?;
    let listener = TcpListener::bind(bind).await?;
    let (pool, _workers) = SessionPool::warm(remote, route.peer).await?;
    let pool = Arc::new(pool);
    let slots = Arc::new(Semaphore::new(STREAM_LIMIT));
    println!("ready {}", listener.local_addr()?);
    loop {
        let (socket, _) = listener.accept().await?;
        let Ok(slot) = slots.clone().try_acquire_owned() else {
            continue;
        };
        let route = route.clone();
        let pool = pool.clone();
        tokio::spawn(async move {
            let _slot = slot;
            if let Err(e) = ingress_stream(socket, pool, route, mode).await {
                eprintln!("ingress: {e}");
            }
        });
    }
}

async fn reject(stream: &mut Stream, status: u8) -> Result<()> {
    stream.write_all(&[status]).await?;
    stream.shutdown().await?;
    Ok(())
}

async fn egress_stream(
    mut stream: Stream,
    route: Route,
    session: &udp::Session,
    udp_enabled: bool,
    copy_mode: CopyMode,
) -> Result<()> {
    let request = match timeout(ESTABLISH, auth::authorize(&mut stream, &route)).await? {
        Ok(request) => request,
        Err(_) => {
            reject(&mut stream, 2).await?;
            return Ok(());
        }
    };
    if udp_enabled && matches!((request.mode, request.channel), (1, 0) | (2, 1..)) {
        let (recv, send) = stream.into_inner();
        return udp::egress(session, request, send, recv, route.target).await;
    }
    if udp_enabled || !matches!((request.mode, request.channel), (0, 0)) {
        reject(&mut stream, 4).await?;
        return Ok(());
    }
    let target = timeout(ESTABLISH, async {
        // Dial the configured target only after validating the signed request.
        match TcpStream::connect(route.target).await {
            Ok(target) => {
                target.set_nodelay(true)?;
                stream.write_all(&[0]).await?;
                Ok::<_, anyhow::Error>(Some(target))
            }
            Err(_) => {
                reject(&mut stream, 1).await?;
                Ok(None)
            }
        }
    })
    .await
    .context("egress establishment timed out")??;
    if let Some(socket) = target {
        relay(socket, stream, copy_mode).await?;
    }
    Ok(())
}

async fn accept_streams(
    session: &Arc<udp::Session>,
    route: Route,
    slots: Arc<Semaphore>,
    udp_enabled: bool,
    copy_mode: CopyMode,
) {
    while let Ok((mut send, mut recv)) = session.conn.accept_bi().await {
        let Ok(slot) = slots.clone().try_acquire_owned() else {
            let _ = recv.stop(0u32.into());
            let _ = send.reset(0u32.into());
            continue;
        };
        let route = route.clone();
        let session = session.clone();
        tokio::spawn(async move {
            let _slot = slot;
            if let Err(e) = egress_stream(
                io::join(recv, send),
                route,
                &session,
                udp_enabled,
                copy_mode,
            )
            .await
            {
                eprintln!("egress: {e}");
            }
        });
    }
}

async fn serve_session(
    conn: Connection,
    route: Route,
    slots: Arc<Semaphore>,
    udp_enabled: bool,
    copy_mode: CopyMode,
) {
    let session = Arc::new(udp::Session::new(conn));
    tokio::select! {
        _ = accept_streams(&session, route, slots, udp_enabled, copy_mode) => {},
        _ = session.receive() => {},
    }
    if let Some(cause) = session.conn.close_reason() {
        eprintln!("egress QUIC session closed: {cause}");
    }
}

pub async fn egress(bind: SocketAddr, route: Route, udp_enabled: bool) -> Result<()> {
    let copy_mode = CopyMode::from_env()?;
    let endpoint = endpoint::egress(bind, &route.identity)?;
    let sessions = Arc::new(Semaphore::new(SESSION_LIMIT));
    let slots = Arc::new(Semaphore::new(STREAM_LIMIT));
    println!("ready {}", endpoint.local_addr()?);
    while let Some(incoming) = endpoint.accept().await {
        let Ok(session) = sessions.clone().try_acquire_owned() else {
            incoming.refuse();
            continue;
        };
        let route = route.clone();
        let slots = slots.clone();
        tokio::spawn(async move {
            let _session = session;
            if let Ok(Ok(conn)) = timeout(ESTABLISH, incoming).await {
                serve_session(conn, route, slots, udp_enabled, copy_mode).await;
            }
        });
    }
    Ok(())
}
