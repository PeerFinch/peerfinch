// Build standalone Windows release candidates without writing resources into
// the user's client tree. No private key or SignPath access is needed here.
package main

import (
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func releaseInfo(release string) (version.Info, error) {
	var vi version.Info
	parts := strings.Split(release, ".")
	if len(parts) != 3 {
		return vi, errors.New("expected a stable major.minor.patch release")
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return vi, errors.New("invalid Windows version component")
		}
		vi.FileVersion[i] = uint16(n)
	}
	vi.ProductVersion = vi.FileVersion
	for k, v := range map[string]string{
		version.ProductName:      "PeerFinch",
		version.FileDescription:  "PeerFinch messenger for AI agents",
		version.OriginalFilename: "peerfinch.exe",
		version.InternalName:     "peerfinch",
		version.ProductVersion:   release + ".0",
		version.FileVersion:      release + ".0",
	} {
		if err := vi.Set(version.LangDefault, k, v); err != nil {
			return vi, err
		}
	}
	return vi, nil
}

func verify(file string, arch winres.Arch, expected version.Info) error {
	bin, err := pe.Open(file)
	if err != nil {
		return err
	}
	defer bin.Close()
	machines := map[winres.Arch]uint16{winres.ArchAMD64: pe.IMAGE_FILE_MACHINE_AMD64, winres.ArchARM64: pe.IMAGE_FILE_MACHINE_ARM64}
	if bin.Machine != machines[arch] {
		return errors.New("unexpected PE architecture")
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	rs, err := winres.LoadFromEXESingleType(f, winres.RT_VERSION)
	if err != nil {
		return err
	}
	data := rs.Get(winres.RT_VERSION, winres.ID(1), version.LangDefault)
	if len(data) == 0 {
		return errors.New("missing PE version info")
	}
	got, err := version.FromBytes(data)
	if err != nil {
		return err
	}
	if got.ProductVersion != expected.ProductVersion || got.FileVersion != expected.FileVersion {
		return errors.New("unexpected PE version")
	}
	table := got.Table().GetMainTranslation()
	for key, value := range expected.Table().GetMainTranslation() {
		if table[key] != value {
			return fmt.Errorf("invalid %s", key)
		}
	}
	return nil
}

func build(client, dest string, arch winres.Arch, info version.Info) error {
	tmp, err := os.MkdirTemp("", "peerfinch-winres-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// Limit the staging tree to the module and its package sources. A stale
	// resource or an executable in the developer's tree cannot enter the build.
	entries, err := os.ReadDir(client)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != "go.mod" && name != "go.sum" && !strings.HasSuffix(name, ".go") {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("expected a regular source file: %s", name)
		}
		data, err := os.ReadFile(filepath.Join(client, name))
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(tmp, name), data, 0600); err != nil {
			return err
		}
	}
	obj := filepath.Join(tmp, "version_windows_"+string(arch)+".syso")
	f, err := os.OpenFile(obj, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	var res winres.ResourceSet
	res.SetVersionInfo(info)
	err = res.WriteObject(f, arch)
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	dir := filepath.Join(dest, "windows-"+string(arch))
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	out := filepath.Join(dir, "peerfinch.exe")
	cmd := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-ldflags=-s -w -buildid=", "-o", out, ".")
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH="+string(arch), "GOWORK=off", "GOFLAGS=")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		return err
	}
	return verify(out, arch, info)
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("run from scripts/signing/windows with one unused destination directory")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		return err
	}
	client := filepath.Join(root, "client")
	var project struct {
		Version string `json:"version"`
	}
	pkg, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return err
	}
	if err = json.Unmarshal(pkg, &project); err != nil {
		return err
	}
	vi, err := releaseInfo(project.Version)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(filepath.Join(client, "main.go"))
	if err != nil {
		return err
	}
	if !strings.Contains(string(source), "\nconst version = "+strconv.Quote(project.Version)+"\n") {
		return errors.New("client and package versions differ")
	}
	dest, err := filepath.Abs(os.Args[1])
	if err != nil {
		return err
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	for _, arch := range []winres.Arch{winres.ArchAMD64, winres.ArchARM64} {
		if err = build(client, dest, arch, vi); err != nil {
			return fmt.Errorf("%s build failed: %w", arch, err)
		}
		fmt.Printf("Verified unsigned Windows %s PE and version %s.0\n", arch, project.Version)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
