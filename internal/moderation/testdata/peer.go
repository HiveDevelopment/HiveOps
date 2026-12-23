// A loopback-only stand-in for a game server. It keeps one player list, removes
// players on clientkick, and appends every received command to a file. It never
// connects to a real game server.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
)

var kick = regexp.MustCompile(`^clientkick (\d+) "[^"]*"$`)

var dvars = map[string]string{"sv_maprotation": "gametype war map mp_rust map mp_terminal", "sv_maprotationcurrent": "", "g_gametype": "war"}

// act answers like the HiveOps game script would, without any game behind it.
func act(name, value, log string) {
	switch name {
	case "hiveops_command":
		if part := strings.Split(value, "|"); len(part) == 5 {
			dvars["hiveops_result"] = part[0] + "|ok|done"
		}
	case "hiveops_probe":
		// The game clock never runs backwards, so the last line's time is used again.
		text, _ := os.ReadFile(log)
		lines := strings.Split(strings.TrimSpace(string(text)), "\n")
		at, _, _ := strings.Cut(lines[len(lines)-1], " ")
		if f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			fmt.Fprintf(f, "%s HIVEOPS;P;%s\n", at, value)
			f.Close()
		}
	case "hiveops_radar":
		clock += 1000
		dvars["hiveops_radar_0"] = fmt.Sprintf("1|mp_rust|%d/4,abc12345,allies,%d,900,90,1,3,1,300,ak47_mp/5,bot00001,axis,0,200,180,1,0,2,0,none", clock, clock%1500)
	}
}

var clock int

func main() {
	players := flag.String("players", "", "file with one 'slot guid name' or 'slot guid name@address' per line, re-read on every request")
	record := flag.String("record", "", "file receiving each command")
	script := flag.String("script", "", "game log to act as the HiveOps game script for; empty means the script is not installed")
	flag.Parse()
	if *script != "" {
		dvars["hiveops_script"] = "2"
		dvars["hiveops_result"] = ""
		dvars["hiveops_radar_0"] = ""
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	fmt.Println(conn.LocalAddr().(*net.UDPAddr).Port)
	buffer := make([]byte, 8192)
	for {
		n, from, err := conn.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		command, ok := strings.CutPrefix(string(buffer[:n]), "\xff\xff\xff\xffrcon\nfixture-password ")
		if !ok {
			continue
		}
		if f, err := os.OpenFile(*record, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600); err == nil {
			fmt.Fprintln(f, command)
			f.Close()
		}
		text, _ := os.ReadFile(*players)
		lines := strings.FieldsFunc(string(text), func(r rune) bool { return r == '\n' || r == '\r' })
		reply := ""
		if command == "status" {
			reply = "map: mp_rust\nnum score ping guid name lastmsg address qport rate\n"
			for _, line := range lines {
				if v := strings.SplitN(line, " ", 3); len(v) == 3 {
					name, address, found := strings.Cut(v[2], "@")
					if !found {
						address = "192.0.2.1"
					}
					reply += fmt.Sprintf("%s 100 40 %s %s 0 %s:28960 1 25000\n", v[0], v[1], name, address)
				}
			}
		} else if name, value, ok := strings.Cut(strings.TrimPrefix(command, "set "), " "); ok && *script != "" && strings.HasPrefix(command, "set hiveops_") {
			act(name, strings.Trim(value, `"`), *script)
		} else if value, ok := dvars[command]; ok {
			reply = fmt.Sprintf("\"%s\" is: \"%s^7\" default: \"^7\"\n", command, value)
		} else if m := kick.FindStringSubmatch(command); m != nil {
			kept := ""
			for _, line := range lines {
				if !strings.HasPrefix(line, m[1]+" ") {
					kept += line + "\n"
				}
			}
			os.WriteFile(*players, []byte(kept), 0600)
		}
		conn.WriteToUDP([]byte("\xff\xff\xff\xffprint\n"+reply), from)
	}
}
