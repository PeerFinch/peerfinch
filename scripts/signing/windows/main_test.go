package main

import (
	"testing"

	"github.com/tc-hib/winres/version"
)

func TestWindowsVersion(t *testing.T) {
	vi, err := releaseInfo("1.2.65535")
	if err != nil {
		t.Fatal(err)
	}
	read, err := version.FromBytes(vi.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tab := read.Table().GetMainTranslation()
	if read.ProductVersion != [4]uint16{1, 2, 65535, 0} || read.ProductVersion != read.FileVersion ||
		tab[version.ProductName] != "PeerFinch" || tab[version.OriginalFilename] != "peerfinch.exe" ||
		tab[version.FileVersion] != "1.2.65535.0" || tab[version.ProductVersion] != tab[version.FileVersion] {
		t.Fatal("wrong PE metadata")
	}
	for _, bad := range []string{"", "1.2", "1.2.3.4", "1..1", "00.1.2", "1.2.-1", "1.2.65536", "1.2.3-alpha.1", "0.0.1\n"} {
		if _, err = releaseInfo(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
