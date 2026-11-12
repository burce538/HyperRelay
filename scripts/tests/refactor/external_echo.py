"""Short content fixture, TCP and UDP on the same original-target VM port."""
import socket,sys,threading
host,port=sys.argv[1],int(sys.argv[2])
def tcp():
    s=socket.socket();s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1);s.bind((host,port));s.listen(16)
    def serve(c):
        with c:
            while True:
                b=c.recv(65536)
                if not b:return
                c.sendall(b)
    while True:
        c,_=s.accept();threading.Thread(target=serve,args=(c,),daemon=True).start()
threading.Thread(target=tcp,daemon=True).start()
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.bind((host,port))
while True:
    b,a=s.recvfrom(65535);s.sendto(b,a)
