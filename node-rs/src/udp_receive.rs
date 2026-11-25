use anyhow::{ensure, Context, Result};
use std::{io, net::SocketAddr};
use tokio::net::UdpSocket;

#[cfg(target_os = "linux")]
const MAX_BATCH: usize = 16;
const PACKET_CAPACITY: usize = u16::MAX as usize;

struct Packet {
    bytes: Box<[u8]>,
    address: Option<SocketAddr>,
    length: usize,
}

pub struct Receiver {
    packets: Vec<Packet>,
}

impl Receiver {
    pub fn from_env() -> Result<Self> {
        let batch = match std::env::var("NYANPASS_UDP_RX_BATCH") {
            Ok(value) => value.parse().context("invalid UDP receive batch")?,
            Err(std::env::VarError::NotPresent) => 1,
            Err(error) => return Err(error.into()),
        };
        ensure!(
            matches!(batch, 1 | 8 | 16),
            "UDP receive batch must be 1, 8 or 16"
        );
        ensure!(
            cfg!(target_os = "linux") || batch == 1,
            "UDP batch receive requires Linux"
        );
        Ok(Self {
            packets: (0..batch)
                .map(|_| Packet {
                    bytes: vec![0; PACKET_CAPACITY].into_boxed_slice(),
                    address: None,
                    length: 0,
                })
                .collect(),
        })
    }

    pub async fn receive(&mut self, socket: &UdpSocket) -> io::Result<usize> {
        #[cfg(target_os = "linux")]
        if self.packets.len() > 1 {
            return socket
                .async_io(tokio::io::Interest::READABLE, || {
                    linux::receive(socket, &mut self.packets)
                })
                .await;
        }
        let first = &mut self.packets[0];
        let (length, address) = socket.recv_from(&mut first.bytes).await?;
        first.address = Some(address);
        first.length = length;
        Ok(1)
    }

    pub fn packets(&self, count: usize) -> impl Iterator<Item = Option<(SocketAddr, &[u8])>> {
        self.packets[..count].iter().map(|packet| {
            packet
                .address
                .map(|address| (address, &packet.bytes[..packet.length]))
        })
    }
}

#[cfg(target_os = "linux")]
mod linux {
    use super::{io, Packet, SocketAddr, MAX_BATCH};
    use libc::{iovec, mmsghdr, sockaddr_in, sockaddr_in6, sockaddr_storage};
    use std::{
        mem::{size_of, zeroed},
        net::{Ipv4Addr, Ipv6Addr, SocketAddrV6},
        os::fd::AsRawFd,
        ptr,
    };
    use tokio::net::UdpSocket;

    pub fn receive(socket: &UdpSocket, packets: &mut [Packet]) -> io::Result<usize> {
        // These C structs contain integer and nullable pointer fields. Prepare all
        // metadata before the syscall, with one distinct buffer per vector.
        let mut addresses: [sockaddr_storage; MAX_BATCH] = unsafe { zeroed() };
        let mut vectors: [iovec; MAX_BATCH] = unsafe { zeroed() };
        let mut headers: [mmsghdr; MAX_BATCH] = unsafe { zeroed() };
        for (i, packet) in packets.iter_mut().enumerate() {
            vectors[i].iov_base = packet.bytes.as_mut_ptr().cast();
            vectors[i].iov_len = packet.bytes.len();
            let header = &mut headers[i].msg_hdr;
            header.msg_name = (&mut addresses[i] as *mut sockaddr_storage).cast();
            header.msg_namelen = size_of::<sockaddr_storage>() as _;
            header.msg_iov = &mut vectors[i];
            header.msg_iovlen = 1;
        }
        // The fd is nonblocking and every pointer stays valid for this call.
        let count = unsafe {
            libc::recvmmsg(
                socket.as_raw_fd(),
                headers.as_mut_ptr(),
                packets.len() as _,
                libc::MSG_DONTWAIT as _,
                ptr::null_mut(),
            )
        };
        if count < 0 {
            return Err(io::Error::last_os_error());
        }
        for (i, packet) in packets.iter_mut().take(count as usize).enumerate() {
            let header = &headers[i];
            packet.length = header.msg_len as usize;
            packet.address = if header.msg_hdr.msg_flags & libc::MSG_TRUNC != 0
                || packet.length > packet.bytes.len()
            {
                None
            } else {
                decode(&addresses[i], header.msg_hdr.msg_namelen as usize)
            };
        }
        Ok(count as usize)
    }

    fn decode(storage: &sockaddr_storage, length: usize) -> Option<SocketAddr> {
        // sockaddr_storage provides alignment and capacity for both address types.
        let ptr = storage as *const sockaddr_storage;
        match storage.ss_family as i32 {
            libc::AF_INET if length >= size_of::<sockaddr_in>() => {
                let addr = unsafe { &*ptr.cast::<sockaddr_in>() };
                Some(
                    (
                        Ipv4Addr::from(addr.sin_addr.s_addr.to_ne_bytes()),
                        u16::from_be(addr.sin_port),
                    )
                        .into(),
                )
            }
            libc::AF_INET6 if length >= size_of::<sockaddr_in6>() => {
                let addr = unsafe { &*ptr.cast::<sockaddr_in6>() };
                Some(
                    SocketAddrV6::new(
                        Ipv6Addr::from(addr.sin6_addr.s6_addr),
                        u16::from_be(addr.sin6_port),
                        u32::from_be(addr.sin6_flowinfo),
                        addr.sin6_scope_id,
                    )
                    .into(),
                )
            }
            _ => None,
        }
    }
}

#[cfg(all(test, target_os = "linux"))]
mod tests {
    use super::*;

    #[tokio::test]
    async fn batch_preserves_ipv6_source_and_full_udp_payload() -> Result<()> {
        let socket = UdpSocket::bind("[::1]:0").await?;
        let sender = UdpSocket::bind("[::1]:0").await?;
        let payload = vec![0x5a; 65_000];
        sender.send_to(&payload, socket.local_addr()?).await?;
        let mut receiver = Receiver {
            packets: (0..8)
                .map(|_| Packet {
                    bytes: vec![0; PACKET_CAPACITY].into_boxed_slice(),
                    address: None,
                    length: 0,
                })
                .collect(),
        };
        let count =
            tokio::time::timeout(std::time::Duration::from_secs(2), receiver.receive(&socket))
                .await??;
        assert_eq!(count, 1);
        assert_eq!(
            receiver.packets(count).next(),
            Some(Some((sender.local_addr()?, payload.as_slice())))
        );
        Ok(())
    }
}
