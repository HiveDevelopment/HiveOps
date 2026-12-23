// A loopback-only development peer. It never connects to a real game server.
package main

import (
	"flag"
	"fmt"
	"net"
	"strings"
)

func main() {
	port := flag.Int("port", 0, "loopback UDP port")
	flag.Parse()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: *port})
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	fmt.Println(conn.LocalAddr().(*net.UDPAddr).Port)
	buffer := make([]byte, 8192)

	for {
		n, peer, err := conn.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		request := string(buffer[:n])
		if request == "\xff\xff\xff\xffrcon\nfixture-password status" {
			conn.WriteToUDP([]byte("\xff\xff\xff\xffprint\nmap: mp_terminal\nnum score ping guid name lastmsg address qport rate\n0 1800 42 abc12345 Same Name 0 192.0.2.1:28960 1 25000\n1 900 80 def67890 Same Name 0 192.0.2.2:28960 2 25000\n"), peer)
			continue
		}
		prefix := "\xff\xff\xff\xffgetinfo\n"
		if !strings.HasPrefix(request, prefix) {
			continue
		}
		challenge := strings.TrimPrefix(request, prefix)
		if strings.ContainsAny(challenge, "\r\n\\") {
			continue
		}

		clients := 2
		reply := fmt.Sprintf("\xff\xff\xff\xffinfoResponse\n\\challenge\\%s\\gamename\\IW4\\hostname\\SIMULATOR - community layout\\mapname\\mp_terminal\\gametype\\war\\clients\\%d\\sv_maxclients\\18", challenge, clients)
		conn.WriteToUDP([]byte(reply), peer)
	}
}
