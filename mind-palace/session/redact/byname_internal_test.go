package redact

import "testing"

func TestOnNetwork(t *testing.T) {
	for dir, want := range map[string]struct{ windows, others bool }{
		``:                                    {},
		`/work`:                               {},
		`C:\work`:                             {},
		`C:/work`:                             {},
		`\work`:                               {},
		`work`:                                {},
		`\\server\share`:                      {windows: true},
		`//server/share`:                      {windows: true}, // the local folder /server/share of the others
		`\/server/share`:                      {windows: true},
		`/\server\share`:                      {windows: true},
		`\\?\UNC\server\share`:                {windows: true},
		`//?/unc/server/share`:                {windows: true},
		`\\.\UNC\server\share`:                {windows: true},
		`\??\UNC\server\share`:                {windows: true},
		`\\?\GLOBALROOT\Device\Mup\server\s`:  {windows: true},
		`\\?\C:\work`:                         {},
		`\\.\C:\work`:                         {},
		`\??\C:\work`:                         {},
		`\\?\C:`:                              {},
		`\\.\C:\..\UNC\server\share`:          {windows: true},
		`\\?\C:x`:                             {windows: true},
		`file:///work`:                        {},
		`file:/work`:                          {},
		`file://localhost/work`:               {},
		`FILE://LocalHost/C:/work`:            {},
		`file:///C:/work`:                     {},
		`file://server/share`:                 {true, true},
		`File://server/share`:                 {true, true},
		`file:////server/share`:               {windows: true},
		`file:///%5C%5Cserver/share`:          {windows: true},
		`file:///%00/bad/path/XABcAHMAXABzAA`: {windows: true}, // the UTF-16 of \\s\s
	} {
		if got := onNetwork(true, dir); got != want.windows {
			t.Errorf("Windows: %q = %v", dir, got)
		}
		if got := onNetwork(false, dir); got != want.others {
			t.Errorf("another system: %q = %v", dir, got)
		}
	}
}
