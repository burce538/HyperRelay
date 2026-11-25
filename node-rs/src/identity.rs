use anyhow::{anyhow, ensure, Context, Result};
use base64::{engine::general_purpose::STANDARD_NO_PAD, Engine};
use ring::{
    rand::SystemRandom,
    signature::{Ed25519KeyPair, KeyPair},
};
use std::{
    fs::{self, OpenOptions},
    io::Write,
    path::Path,
};

pub type PublicKey = [u8; 32];

pub fn decode_public(value: &str) -> Result<PublicKey> {
    STANDARD_NO_PAD
        .decode(value)?
        .try_into()
        .map_err(|_| anyhow!("expected a 32-byte Ed25519 public key"))
}

pub struct Identity {
    pub signer: Ed25519KeyPair,
    pub der: Vec<u8>,
}

impl Identity {
    pub fn load(path: &Path) -> Result<Self> {
        let der = fs::read(path).context("read identity file")?;
        let signer = Ed25519KeyPair::from_pkcs8(&der)
            .map_err(|_| anyhow!("invalid Ed25519 PKCS#8 identity"))?;
        Ok(Self { signer, der })
    }

    pub fn create(path: &Path) -> Result<String> {
        let der = Ed25519KeyPair::generate_pkcs8(&SystemRandom::new())
            .map_err(|_| anyhow!("key generation failed"))?;
        let signer = Ed25519KeyPair::from_pkcs8(der.as_ref())
            .map_err(|_| anyhow!("invalid generated identity"))?;
        let mut opts = OpenOptions::new();
        opts.write(true).create_new(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        let mut file = opts.open(path).context("create new identity file")?;
        file.write_all(der.as_ref())?;
        file.sync_all()?;
        Ok(STANDARD_NO_PAD.encode(signer.public_key().as_ref()))
    }
}

pub fn verify(peer: &PublicKey, message: &[u8], signature: &[u8]) -> Result<()> {
    let key = ring::signature::UnparsedPublicKey::new(&ring::signature::ED25519, peer);
    ensure!(
        key.verify(message, signature).is_ok(),
        "invalid peer signature"
    );
    Ok(())
}
