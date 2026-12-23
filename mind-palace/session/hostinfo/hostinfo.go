// Package hostinfo describes the machine the process runs on.
package hostinfo

import (
	"net"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Read collects host details. IP and MAC come from the first interface that is
// up, not loopback, has a hardware address and an IPv4 address; they stay nil
// when no interface qualifies.
func Read() session.HostInfo {
	hostname, _ := os.Hostname()
	h := session.HostInfo{
		Hostname:  hostname,
		UID:       -1,
		Platform:  runtime.GOOS,
		Arch:      runtime.GOARCH,
		OSRelease: kernel("osrelease", "-r"),
		OSType:    kernel("ostype", "-s"),
	}
	if u, err := user.Current(); err == nil {
		h.Username = u.Username
		if uid, err := strconv.Atoi(u.Uid); err == nil {
			h.UID = uid
		}
	}
	h.IP, h.MAC = primaryInterface()
	return h
}

func primaryInterface() (ip, mac *string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil {
				continue
			}
			addr, hw := ipNet.IP.String(), iface.HardwareAddr.String()
			return &addr, &hw
		}
	}
	return nil, nil
}

// kernel returns what uname prints for flag, from the file Linux keeps it in
// (/proc/sys/kernel/<name>) or, without one, from uname: a file read costs
// no process at a session's start.
func kernel(name, flag string) string {
	if runtime.GOOS == "linux" {
		if b, err := os.ReadFile("/proc/sys/kernel/" + name); err == nil {
			if v := strings.TrimSpace(string(b)); v != "" {
				return v
			}
		}
	}
	return uname(flag)
}

// uname returns the output of uname with the given flag; the standard library
// has no portable kernel-release call (syscall.Uname is Linux-only).
func uname(flag string) string {
	out, err := exec.Command("uname", flag).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
