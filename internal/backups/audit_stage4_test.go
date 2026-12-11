//go:build development

package backups

import (
	"bytes"
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gestor-documental/internal/config"
	"gestor-documental/internal/network"
)

type localTLSFiles struct {
	paths     map[string][]byte
	forbidden [][]byte
}

func stage4LocalIdentity(t *testing.T, inst *testInstallation) localTLSFiles {
	t.Helper()
	c := inst.cfg
	sock, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.ListenAddress = sock.Addr().String()
	sock.Close()
	c.PublicURL = "http://" + c.ListenAddress
	c.PreviewConverter = filepath.Join(inst.home, "local-only", "soffice")
	path := filepath.Join(inst.home, "config.json")
	if err = config.InitializeWith(path, func(v *config.Config) { *v = c }); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err = os.WriteFile(filepath.Join(inst.home, "connection.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := network.New(path, c)
	if err = s.Start(func(config.Config) http.Handler { return http.NotFoundHandler() }); err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	if err = s.PrepareAuthority(); err != nil {
		t.Fatal(err)
	}
	if err = s.Apply("managed", s.Diagnose(context.Background()).Revision); err != nil {
		t.Fatal(err)
	}
	inst.cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	inst.svc.Config = inst.cfg
	inst.identity.Config = inst.cfg
	if _, err = inst.db.Writer.Exec("UPDATE preview_settings SET converter_path='/legacy/portable-converter'"); err != nil {
		t.Fatal(err)
	}
	out := localTLSFiles{paths: map[string][]byte{}, forbidden: [][]byte{[]byte(c.PreviewConverter), []byte("/legacy/portable-converter"), []byte(inst.cfg.ManagedCAFingerprint), []byte("PRIVATE KEY")}}
	for _, file := range []string{path, filepath.Join(c.StateDirectory, "network-tls", "authority.pem"), filepath.Join(c.StateDirectory, "network-tls", "server.pem")} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		out.paths[file] = data
		for b, rest := pem.Decode(data); b != nil; b, rest = pem.Decode(rest) {
			out.forbidden = append(out.forbidden, b.Bytes, pem.EncodeToMemory(b))
		}
	}
	return out
}

func assertNoStage4Identity(t *testing.T, pkg *Package, local localTLSFiles) {
	t.Helper()
	for name, entry := range pkg.Files {
		if strings.Contains(name, "network-tls") {
			t.Fatal("TLS file exported")
		}
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range local.forbidden {
			if bytes.Contains(data, secret) {
				t.Fatal("installation identity in archive entry", name)
			}
		}
	}
}
func (local localTLSFiles) assertPreserved(t *testing.T, inst *testInstallation) {
	t.Helper()
	for path, before := range local.paths {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, before) {
			t.Fatal("local identity changed", filepath.Base(path))
		}
	}
	var legacy string
	if err := inst.db.Reader.QueryRow("SELECT converter_path FROM preview_settings").Scan(&legacy); err != nil || legacy != "" {
		t.Fatal("imported legacy selection", err)
	}
}
func TestAID06LegacyPortableSelectionIsDiscarded(t *testing.T) {
	row := map[string]any{"converter_path": "/legacy/untrusted", "enabled": 1}
	normalizeRow("preview_settings", row, nil, "full")
	if row["converter_path"] != "" || row["enabled"] != 1 {
		t.Fatal("legacy converter survived normalization")
	}
}
