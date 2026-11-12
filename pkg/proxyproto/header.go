package proxyproto

import (
	"fmt"
	"net"
)

// FormatProxyV1Header 构造标准的 HAProxy PROXY Protocol v1 文本报头
// 规范示例: "PROXY TCP4 1.2.3.4 5.6.7.8 1234 80\r\n"
func FormatProxyV1Header(clientAddr, destAddr net.Addr) []byte {
	srcTCP, ok1 := clientAddr.(*net.TCPAddr)
	dstTCP, ok2 := destAddr.(*net.TCPAddr)
	if !ok1 || !ok2 {
		return nil
	}
	proto := "TCP4"
	if srcTCP.IP.To4() == nil {
		proto = "TCP6"
	}
	return []byte(fmt.Sprintf("PROXY %s %s %s %d %d\r\n", proto, srcTCP.IP.String(), dstTCP.IP.String(), srcTCP.Port, dstTCP.Port))
}
