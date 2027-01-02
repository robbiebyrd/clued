package redact

import (
	"context"
	"runtime"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// How the folders of a write or a question are judged that come out of a file, which
// can be from any machine and can name any host.
type fromFile int

const (
	// otherFolders goes by the names of all folders.
	otherFolders fromFile = iota + 1
	// localFolders goes by the name of a folder on the network only.
	localFolders
)

type fromFileKey struct{}

// ByName has a store with LocalFolders judge the folders that it is given with ctx by
// their names, as a server does: its file system is asked for none of them. The
// symlinks of the patterns, which are the user's own, still count.
func ByName(ctx context.Context) context.Context {
	return context.WithValue(ctx, fromFileKey{}, otherFolders)
}

// NetworkByName is ByName for the folders on the network alone. A question for one
// goes to the host in its name, with the user's login on Windows.
func NetworkByName(ctx context.Context) context.Context {
	return context.WithValue(ctx, fromFileKey{}, localFolders)
}

// OnlyByName reports whether ctx lets the file system be asked for dir no more, for what
// else looks at the folders of a file.
func OnlyByName(ctx context.Context, dir string) bool { return byName(ctx, dir) }

// byName reports whether the file system must not be asked for dir.
func byName(ctx context.Context, dir string) bool {
	how, _ := ctx.Value(fromFileKey{}).(fromFile)
	return how == otherFolders || how == localFolders && onNetwork(runtime.GOOS == "windows", dir)
}

// onNetwork reports whether the name of a folder is one of the network, by the rules
// of Windows or those of the other systems: a file: address with a host, and on
// Windows a path that begins with two separators or as a device, unless it is a drive.
func onNetwork(windows bool, dir string) bool {
	if value.IsAddress(dir) {
		if rest, is := strings.CutPrefix(dir[len("file:"):], "//"); is {
			host, _, _ := strings.Cut(rest, "/")
			if host != "" && !strings.EqualFold(host, "localhost") {
				return true
			}
		}
	}
	if !windows {
		return false
	}
	folder, _ := value.Folder(dir)
	folder = strings.ReplaceAll(folder, `\`, "/")
	device, is := strings.CutPrefix(folder, "/??/")
	if !is && !strings.HasPrefix(folder, "//") {
		return false
	}
	if !is {
		if device, is = strings.CutPrefix(folder, "//?/"); !is {
			device, is = strings.CutPrefix(folder, "//./")
		}
	}
	// Above a drive are the other devices, the network among them.
	drive := is && len(device) > 1 && device[1] == ':' && (len(device) == 2 || device[2] == '/') && !strings.Contains(device, "..")
	return !drive
}
