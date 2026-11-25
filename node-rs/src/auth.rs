//! Application handshake on a QUIC bidirectional stream. See pkg/tunnel/security_exchange.go.
use crate::identity::{verify, Identity, PublicKey};
use anyhow::{anyhow, ensure, Result};
use ring::{
    rand::{SecureRandom, SystemRandom},
    signature::KeyPair,
};
use std::{
    net::{IpAddr, SocketAddr},
    num::NonZeroU64,
    sync::Arc,
};
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt};

const MAGIC: [u8; 3] = [0xee, 0x53, 2];
const SERVER: &[u8] = b"hyperrelay-server-v2";
const CLIENT: &[u8] = b"hyperrelay-client-v2";

#[derive(Clone, Copy)]
pub struct Request {
    pub mode: u8,
    pub channel: u32,
}

pub const TCP: Request = Request {
    mode: 0,
    channel: 0,
};
pub const FRAMED: Request = Request {
    mode: 1,
    channel: 0,
};

#[derive(Clone)]
pub struct Route {
    pub identity: Arc<Identity>,
    pub peer: PublicKey,
    pub scope: NonZeroU64,
    pub target: SocketAddr,
}

fn nonce() -> Result<[u8; 32]> {
    let mut bytes = [0; 32];
    SystemRandom::new()
        .fill(&mut bytes)
        .map_err(|_| anyhow!("nonce generation failed"))?;
    Ok(bytes)
}

pub async fn request(
    io: &mut (impl AsyncRead + AsyncWrite + Unpin),
    route: &Route,
    request: Request,
) -> Result<()> {
    let client = nonce()?;
    io.write_all(&[&MAGIC[..], &client].concat()).await?;
    let mut challenge = [0; 96];
    io.read_exact(&mut challenge).await?;
    let (server, signature) = challenge.split_at(32);
    verify(&route.peer, &[SERVER, &client, server].concat(), signature)?;

    let host = route.target.ip().to_string();
    let mut body = vec![request.mode];
    body.extend_from_slice(&route.scope.get().to_be_bytes());
    body.extend_from_slice(&request.channel.to_be_bytes());
    body.extend_from_slice(&route.target.port().to_be_bytes());
    body.push(host.len().try_into()?);
    body.extend_from_slice(host.as_bytes());
    body.extend_from_slice(route.identity.signer.public_key().as_ref());
    let sig = route
        .identity
        .signer
        .sign(&[CLIENT, &route.peer, &client, server, &body].concat());
    body.extend_from_slice(sig.as_ref());
    io.write_all(&body).await?;
    let status = io.read_u8().await?;
    ensure!(status == 0, "egress rejected stream (status {status})");
    Ok(())
}

pub async fn authorize(
    io: &mut (impl AsyncRead + AsyncWrite + Unpin),
    route: &Route,
) -> Result<Request> {
    let mut hello = [0; 35];
    io.read_exact(&mut hello).await?;
    ensure!(hello[..3] == MAGIC, "unknown handshake");
    let client = &hello[3..];
    let server = nonce()?;
    let sig = route
        .identity
        .signer
        .sign(&[SERVER, client, &server].concat());
    io.write_all(&[&server[..], sig.as_ref()].concat()).await?;

    let mut header = [0; 16];
    io.read_exact(&mut header).await?;
    let n = usize::from(header[15]);
    ensure!(n != 0, "empty target");
    let mut tail = vec![0; n + 32 + 64];
    io.read_exact(&mut tail).await?;
    let (host, rest) = tail.split_at(n);
    let (peer, signature) = rest.split_at(32);
    ensure!(peer == route.peer, "unknown ingress");
    let transcript = [
        CLIENT,
        route.identity.signer.public_key().as_ref(),
        client,
        &server,
        &header,
        host,
        peer,
    ]
    .concat();
    verify(&route.peer, &transcript, signature)?;
    ensure!(
        header[1..9] == route.scope.get().to_be_bytes(),
        "scope denied"
    );
    let ip: IpAddr = std::str::from_utf8(host)?.parse()?;
    ensure!(
        ip == route.target.ip() && header[13..15] == route.target.port().to_be_bytes(),
        "target denied"
    );
    let channel = u32::from_be_bytes(header[9..13].try_into()?);
    Ok(Request {
        mode: header[0],
        channel,
    })
}
