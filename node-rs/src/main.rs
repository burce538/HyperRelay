#[cfg(unix)]
mod agent_bridge;
mod auth;
mod endpoint;
mod forwarding;
mod identity;
mod session_pool;
mod udp;
mod udp_receive;

use anyhow::{bail, ensure, Result};
use auth::Route;
use identity::{decode_public, Identity};
use std::{env, net::SocketAddr, path::Path, sync::Arc};

fn route(target: &str, scope: &str, key: &str, peer: &str) -> Result<Route> {
    let target: SocketAddr = target.parse()?;
    ensure!(
        target.port() != 0 && !target.ip().is_unspecified(),
        "expected a concrete target IP and port"
    );
    Ok(Route {
        identity: Arc::new(Identity::load(Path::new(key))?),
        target,
        scope: scope.parse()?,
        peer: decode_public(peer)?,
    })
}

#[tokio::main]
async fn main() -> Result<()> {
    let args: Vec<_> = env::args().skip(1).collect();
    match args.as_slice() {
        #[cfg(unix)]
        [cmd, path] if cmd == "agent-bridge" => agent_bridge::run(Path::new(path)).await?,
        [cmd, path] if cmd == "keygen" => println!("{}", Identity::create(Path::new(path))?),
        [cmd, bind, remote, target, scope, key, peer] if cmd == "ingress" => {
            forwarding::ingress(bind.parse()?, remote.parse()?, route(target, scope, key, peer)?).await?;
        }
        [cmd, bind, target, scope, key, peer] if cmd == "egress" => {
            forwarding::egress(bind.parse()?, route(target, scope, key, peer)?, false).await?;
        }
        [cmd, bind, target, scope, key, peer] if cmd == "egress-udp" => {
            udp::observe();
            forwarding::egress(bind.parse()?, route(target, scope, key, peer)?, true).await?;
        }
        [cmd, bind, remote, target, scope, key, peer, mode] if cmd == "ingress-udp" => {
            ensure!(mode == "auto" || mode == "stream", "expected auto or stream");
            udp::observe();
            udp::ingress(bind.parse()?, remote.parse()?, route(target, scope, key, peer)?, mode == "auto").await?;
        }
        _ => bail!("usage:\n  nyanpass-node-rs keygen NEW_KEY_FILE\n  nyanpass-node-rs ingress TCP_LISTEN QUIC_PEER TARGET_IP:PORT SCOPE KEY_FILE PEER_PUBLIC\n  nyanpass-node-rs egress[-udp] QUIC_LISTEN TARGET_IP:PORT SCOPE KEY_FILE PEER_PUBLIC\n  nyanpass-node-rs ingress-udp UDP_LISTEN QUIC_PEER TARGET_IP:PORT SCOPE KEY_FILE PEER_PUBLIC auto|stream"),
    }
    Ok(())
}
