use crate::identity::{Identity, PublicKey};
use crate::session_pool::STREAMS_PER_SESSION;
use ::time::{Duration as CertDuration, OffsetDateTime};
use anyhow::{ensure, Context, Result};
use quinn::{
    crypto::rustls::{QuicClientConfig, QuicServerConfig},
    Endpoint, EndpointConfig, ServerConfig, TokioRuntime,
};
use rustls::{
    client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier},
    crypto::{ring::default_provider, verify_tls13_signature},
    pki_types::{CertificateDer, PrivatePkcs8KeyDer, ServerName, UnixTime},
    DigitallySignedStruct, Error, SignatureScheme,
};
use std::{net::SocketAddr, sync::Arc, time::Duration};
use x509_parser::{oid_registry::OID_SIG_ED25519, prelude::*};

const ALPN: &[u8] = b"hyperrelay-quic";
const UDP_BUFFER_BYTES: usize = 7 * 1024 * 1024;

fn bind_udp(bind: SocketAddr, server: Option<ServerConfig>) -> Result<Endpoint> {
    let udp = std::net::UdpSocket::bind(bind)?;
    let socket = socket2::SockRef::from(&udp);
    // Match the buffer size requested by quic-go. The operating system may clamp it.
    let _ = socket.set_recv_buffer_size(UDP_BUFFER_BYTES);
    let _ = socket.set_send_buffer_size(UDP_BUFFER_BYTES);
    Ok(Endpoint::new(
        EndpointConfig::default(),
        server,
        udp,
        Arc::new(TokioRuntime),
    )?)
}

#[derive(Debug)]
struct PinnedPeer(PublicKey);

impl ServerCertVerifier for PinnedPeer {
    fn verify_server_cert(
        &self,
        cert: &CertificateDer<'_>,
        _: &[CertificateDer<'_>],
        _: &ServerName<'_>,
        _: &[u8],
        now: UnixTime,
    ) -> Result<ServerCertVerified, Error> {
        let invalid = || Error::General("invalid pinned node certificate".into());
        let (rest, leaf) = X509Certificate::from_der(cert.as_ref()).map_err(|_| invalid())?;
        let now = i64::try_from(now.as_secs()).map_err(|_| invalid())?;
        let key = leaf.public_key();
        if !rest.is_empty()
            || key.algorithm.algorithm != OID_SIG_ED25519
            || key.subject_public_key.data.as_ref() != self.0
            || now < leaf.validity().not_before.timestamp()
            || now >= leaf.validity().not_after.timestamp()
        {
            return Err(invalid());
        }
        leaf.verify_signature(None).map_err(|_| invalid())?;
        Ok(ServerCertVerified::assertion())
    }

    fn verify_tls12_signature(
        &self,
        _: &[u8],
        _: &CertificateDer<'_>,
        _: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, Error> {
        Err(Error::General("QUIC requires TLS 1.3".into()))
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        sig: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, Error> {
        verify_tls13_signature(
            message,
            cert,
            sig,
            &default_provider().signature_verification_algorithms,
        )
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        vec![SignatureScheme::ED25519]
    }
}

fn transport() -> Result<Arc<quinn::TransportConfig>> {
    let send_window_mib: u64 = match std::env::var("NYANPASS_QUIC_SEND_WINDOW_MIB") {
        Ok(value) => value.parse().context("invalid QUIC send window")?,
        Err(std::env::VarError::NotPresent) => 32,
        Err(error) => return Err(error.into()),
    };
    ensure!(
        matches!(send_window_mib, 8 | 16 | 32),
        "QUIC send window must be 8, 16 or 32 MiB"
    );
    let mut config = quinn::TransportConfig::default();
    config
        .max_concurrent_bidi_streams(STREAMS_PER_SESSION.into())
        .max_concurrent_uni_streams(0u32.into())
        .stream_receive_window((16u32 * 1024 * 1024).into())
        .receive_window((32u32 * 1024 * 1024).into())
        .send_window(send_window_mib * 1024 * 1024);
    config.keep_alive_interval(Some(Duration::from_secs(10)));
    config.max_idle_timeout(Some(
        Duration::from_secs(30)
            .try_into()
            .expect("valid QUIC timeout"),
    ));
    config.datagram_receive_buffer_size(Some(1024 * 1024));
    config.datagram_send_buffer_size(1024 * 1024);
    Ok(Arc::new(config))
}

pub fn egress(bind: SocketAddr, identity: &Identity) -> Result<Endpoint> {
    let key = rcgen::KeyPair::try_from(identity.der.as_slice())?;
    let now = OffsetDateTime::now_utc();
    let mut params = rcgen::CertificateParams::new(vec!["hyperrelay-node".to_owned()])?;
    params.not_before = now - CertDuration::minutes(1);
    params.not_after = now + CertDuration::days(365);
    let cert = params.self_signed(&key)?;
    server(
        bind,
        cert.der().clone(),
        PrivatePkcs8KeyDer::from(identity.der.clone()),
    )
}

pub fn server(
    bind: SocketAddr,
    cert: CertificateDer<'static>,
    key: PrivatePkcs8KeyDer<'static>,
) -> Result<Endpoint> {
    let mut tls = rustls::ServerConfig::builder_with_provider(Arc::new(default_provider()))
        .with_protocol_versions(&[&rustls::version::TLS13])?
        .with_no_client_auth()
        .with_single_cert(vec![cert], key.into())?;
    tls.alpn_protocols = vec![ALPN.to_vec()];
    let mut server = quinn::ServerConfig::with_crypto(Arc::new(QuicServerConfig::try_from(tls)?));
    server.transport_config(transport()?);
    bind_udp(bind, Some(server))
}

pub fn ingress(bind: SocketAddr, peer: PublicKey) -> Result<Endpoint> {
    let mut tls = rustls::ClientConfig::builder_with_provider(Arc::new(default_provider()))
        .with_protocol_versions(&[&rustls::version::TLS13])?
        .dangerous()
        .with_custom_certificate_verifier(Arc::new(PinnedPeer(peer)))
        .with_no_client_auth();
    tls.alpn_protocols = vec![ALPN.to_vec()];
    let mut config = quinn::ClientConfig::new(Arc::new(QuicClientConfig::try_from(tls)?));
    config.transport_config(transport()?);
    let mut ep = bind_udp(bind, None)?;
    ep.set_default_client_config(config);
    Ok(ep)
}

pub async fn observe_connection(conn: &quinn::Connection) {
    let mut ticks = tokio::time::interval(Duration::from_secs(1));
    loop {
        ticks.tick().await;
        let stats = conn.stats();
        eprintln!("quic-stats id={} rtt_us={} cwnd={} lost={} tx={} tx_ios={} rx={} rx_ios={} data_blocked={} stream_blocked={}",
            conn.stable_id(), stats.path.rtt.as_micros(), stats.path.cwnd, stats.path.lost_packets,
            stats.udp_tx.datagrams, stats.udp_tx.ios, stats.udp_rx.datagrams, stats.udp_rx.ios,
            stats.frame_tx.data_blocked, stats.frame_tx.stream_data_blocked);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn certificate_requires_pinned_key_valid_time_and_self_signature() {
        let key = rcgen::KeyPair::generate_for(&rcgen::PKCS_ED25519).unwrap();
        let peer = PinnedPeer(key.public_key_raw().try_into().unwrap());
        let mut params = rcgen::CertificateParams::default();
        params.not_before = OffsetDateTime::from_unix_timestamp(1000).unwrap();
        params.not_after = OffsetDateTime::from_unix_timestamp(2000).unwrap();
        let cert = params.self_signed(&key).unwrap();
        let name = ServerName::try_from("hyperrelay-node").unwrap();
        let check = |pin: &PinnedPeer, der: &CertificateDer<'_>, timestamp| {
            let now = UnixTime::since_unix_epoch(Duration::from_secs(timestamp));
            pin.verify_server_cert(der, &[], &name, &[], now).is_ok()
        };
        assert!(check(&peer, cert.der(), 1000));
        assert!(!check(&peer, cert.der(), 999));
        assert!(!check(&peer, cert.der(), 2000));
        assert!(!check(&PinnedPeer([0; 32]), cert.der(), 1500));
        let mut changed = cert.der().to_vec();
        *changed.last_mut().unwrap() ^= 1;
        assert!(!check(&peer, &CertificateDer::from(changed), 1500));
    }
}
