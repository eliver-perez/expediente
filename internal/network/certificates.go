package network

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gestor-documental/internal/config"
	"gestor-documental/internal/storage"
)

const renewalWindow = 30 * 24 * time.Hour

type CertificateStatus struct {
	State       string    `json:"state"`
	Expires     time.Time `json:"expires,omitzero"`
	Authority   string    `json:"authority,omitempty"`
	CAExpires   time.Time `json:"ca_expires,omitzero"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Renewal     string    `json:"renewal"`
	URLs        []string  `json:"urls,omitempty"`
}

func tlsDirectory(c config.Config) string { return filepath.Join(c.StateDirectory, "network-tls") }

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

func certificatePEM(cert *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

// Store each matching key and certificate together. A crash can leave an
// incomplete first installation requiring recovery, never a mixed key pair.
func writeTLSFile(path string, bundle []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".cert-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err = protectTLSPath(file.Name(), false); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil || !privateTLSPath(file.Name(), info) {
		return fmt.Errorf("no se pudo proteger el archivo TLS")
	}
	if _, err = file.Write(bundle); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func readPair(path string) (tls.Certificate, error) {
	var empty tls.Certificate
	dir := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return empty, err
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return empty, err
	}
	if resolved != dir || !dirInfo.IsDir() || !privateTLSPath(dir, dirInfo) {
		return empty, fmt.Errorf("directorio TLS no válido")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return empty, err
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<10 || !privateTLSPath(path, info) {
		return empty, fmt.Errorf("archivo TLS privado no válido")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return empty, err
	}
	pair, err := tls.X509KeyPair(data, data)
	if err == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
	}
	return pair, err
}

func issue(template, parent *x509.Certificate, signer *ecdsa.PrivateKey) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	// crypto/x509 generates a positive random serial when SerialNumber is nil.
	if parent == nil {
		parent, signer = template, key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})...), nil
}

func authority(c config.Config, initialize bool, now time.Time) (tls.Certificate, error) {
	var empty tls.Certificate
	dir := tlsDirectory(c)
	if initialize && c.ManagedCAFingerprint == "" {
		if err := storage.PrepareLocalPrivateDirectory(c.StateDirectory); err != nil {
			return empty, err
		}
		// Only the creator of a brand new directory may create a root. Never
		// recreate an absent key in a directory from an earlier installation.
		err := os.Mkdir(dir, 0700)
		if err == nil {
			if err = protectTLSPath(dir, true); err != nil {
				return empty, err
			}
			info, err := os.Lstat(dir)
			if err != nil || !privateTLSPath(dir, info) {
				return empty, fmt.Errorf("el directorio de la autoridad no es privado")
			}
			id, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 96))
			if err != nil {
				return empty, err
			}
			start := now.Add(-5 * time.Minute)
			t := &x509.Certificate{Subject: pkix.Name{CommonName: fmt.Sprintf("AIDEX CA %024x", id)}, NotBefore: start, NotAfter: start.AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign}
			bundle, err := issue(t, nil, nil)
			if err != nil {
				return empty, err
			}
			if err = writeTLSFile(filepath.Join(dir, "authority.pem"), bundle); err != nil {
				return empty, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return empty, err
		}
	}
	pair, err := readPair(filepath.Join(dir, "authority.pem"))
	if err != nil {
		return empty, err
	}
	cert := pair.Leaf
	_, keyOK := pair.PrivateKey.(*ecdsa.PrivateKey)
	if !keyOK || !cert.IsCA || !cert.MaxPathLenZero || cert.KeyUsage&x509.KeyUsageCertSign == 0 || cert.CheckSignatureFrom(cert) != nil || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) || c.ManagedCAFingerprint != "" && fingerprint(cert) != c.ManagedCAFingerprint {
		return empty, fmt.Errorf("la autoridad TLS requiere recuperación local")
	}
	return pair, nil
}

func publishPublicCA(c config.Config, cert *x509.Certificate) error {
	return writeTLSFile(filepath.Join(tlsDirectory(c), "AIDEX-CA.crt"), certificatePEM(cert))
}

func managedNames(c config.Config) ([]string, error) {
	_, port, _ := net.SplitHostPort(c.ListenAddress)
	ifaces, err := interfaces(port)
	if err != nil {
		return nil, err
	}
	names := []string{"127.0.0.1", "localhost"}
	if host, err := os.Hostname(); err == nil && config.ValidDNSName(host) {
		names = append(names, strings.ToLower(host))
	}
	for _, name := range c.ManagedDNSNames {
		names = append(names, strings.ToLower(name))
	}
	for _, i := range ifaces {
		names = append(names, i.Address)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func leafNames(cert *x509.Certificate) []string {
	names := slices.Clone(cert.DNSNames)
	for _, ip := range cert.IPAddresses {
		names = append(names, ip.String())
	}
	slices.Sort(names)
	return names
}

func managedPair(c config.Config, ca tls.Certificate, names []string, now time.Time) (tls.Certificate, error) {
	path := filepath.Join(tlsDirectory(c), "server.pem")
	pair, err := readPair(path)
	if err == nil {
		cert := pair.Leaf
		pool := x509.NewCertPool()
		pool.AddCert(ca.Leaf)
		_, verifyErr := cert.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: now})
		if verifyErr == nil && slices.Equal(names, leafNames(cert)) && (cert.NotAfter.After(now.Add(renewalWindow)) || cert.NotAfter.Equal(ca.Leaf.NotAfter)) {
			return pair, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return tls.Certificate{}, err
	}
	start := now.Add(-5 * time.Minute)
	end := start.Add(365 * 24 * time.Hour)
	if ca.Leaf.NotAfter.Before(end) {
		end = ca.Leaf.NotAfter
	}
	t := &x509.Certificate{Subject: pkix.Name{CommonName: "AIDEX"}, NotBefore: start, NotAfter: end, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, name := range names {
		if ip := net.ParseIP(name); ip != nil {
			t.IPAddresses = append(t.IPAddresses, ip)
		} else {
			t.DNSNames = append(t.DNSNames, name)
		}
	}
	bundle, err := issue(t, ca.Leaf, ca.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		return tls.Certificate{}, err
	}
	if err = writeTLSFile(path, bundle); err != nil {
		return tls.Certificate{}, err
	}
	return readPair(path)
}

func customPair(c config.Config, now time.Time) (tls.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(c.TLSCertificate, c.TLSPrivateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("no se pudo cargar el certificado y su clave TLS")
	}
	u, _ := url.Parse(c.PublicURL)
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return tls.Certificate{}, err
	}
	pair.Leaf = cert
	if cert.IsCA || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) || cert.VerifyHostname(u.Hostname()) != nil {
		return tls.Certificate{}, fmt.Errorf("vigencia o nombre del certificado TLS no válido")
	}
	if len(cert.ExtKeyUsage) > 0 && !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageAny) {
		return tls.Certificate{}, fmt.Errorf("certificado no autorizado para servidor TLS")
	}
	// Check every supplied issuer and its validity. Trust in the customer's
	// root is provisioned on their clients, and the root can be omitted here.
	child := cert
	for _, der := range pair.Certificate[1:] {
		parent, err := x509.ParseCertificate(der)
		if err != nil || now.Before(parent.NotBefore) || !now.Before(parent.NotAfter) || child.CheckSignatureFrom(parent) != nil {
			return tls.Certificate{}, fmt.Errorf("cadena TLS personalizada no válida")
		}
		child = parent
	}
	return pair, nil
}
