package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Vault struct{ aead cipher.AEAD }

func NewVault(key []byte) (*Vault, error) {
	if len(key) == 0 {
		return nil, nil
	}
	if len(key) != 32 {
		return nil, errors.New("credential key must contain exactly 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead: aead}, nil
}
func (v *Vault) Seal(secret []byte, binding string) (string, error) {
	if v == nil {
		return "", errors.New("credential storage is locked")
	}
	body := v.aead.Seal(nil, nil, secret, []byte(binding))
	return "v1:" + base64.StdEncoding.EncodeToString(body), nil
}
func (v *Vault) Open(envelope, binding string) ([]byte, error) {
	if v == nil || !strings.HasPrefix(envelope, "v1:") {
		return nil, errors.New("credential storage is locked or incompatible")
	}
	body, err := base64.StdEncoding.DecodeString(envelope[3:])
	if err != nil {
		return nil, errors.New("cannot open stored credential")
	}
	plain, err := v.aead.Open(nil, nil, body, []byte(binding))
	if err != nil {
		return nil, errors.New("cannot open stored credential")
	}
	return plain, nil
}
func ReadCredentialKey(encoded, path string) ([]byte, error) {
	if encoded != "" && path != "" {
		return nil, errors.New("set only one of HIVEOPS_CREDENTIAL_KEY and HIVEOPS_CREDENTIAL_KEY_FILE")
	}
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, errors.New("cannot read credential key file")
		}
		defer f.Close()
		if err := checkPrivateFile(f); err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(f, 257))
		if err != nil || len(body) > 256 {
			return nil, errors.New("invalid credential key file")
		}
		encoded = strings.TrimSpace(string(body))
		if encoded == "" {
			return nil, errors.New("credential key file is empty")
		}
	}
	if encoded == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, errors.New("credential key must be base64 encoding of 32 random bytes")
	}
	return key, nil
}

// Key generators create new files only; existing key material is never replaced.
func GenerateCredentialKeyFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("cannot create key directory")
	}
	f, err := createPrivateFile(path)
	if err != nil {
		return errors.New("cannot create credential key file; destination must not exist")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if _, err := io.WriteString(f, base64.StdEncoding.EncodeToString(key)+"\n"); err != nil {
		f.Close()
		os.Remove(path)
		return errors.New("cannot write credential key")
	}
	err = f.Sync()
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func GenerateRCONKeyFiles(directory string) error {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return errors.New("cannot create RCON key directory")
	}
	privatePath := filepath.Join(directory, "rcon-private.pem")
	publicPath := filepath.Join(directory, "rsa-public.key")
	private, err := createPrivateFile(privatePath)
	if err != nil {
		return errors.New("private key destination must not exist")
	}
	public, err := os.OpenFile(publicPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		private.Close()
		os.Remove(privatePath)
		return errors.New("public key destination must not exist")
	}
	success := false
	defer func() {
		private.Close()
		public.Close()
		if !success {
			os.Remove(privatePath)
			os.Remove(publicPath)
		}
	}()
	key, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return err
	}
	if err := pem.Encode(private, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}); err != nil {
		return err
	}
	if _, err := public.Write(x509.MarshalPKCS1PublicKey(&key.PublicKey)); err != nil {
		return err
	}
	if err := private.Sync(); err != nil {
		return err
	}
	if err := public.Sync(); err != nil {
		return err
	}
	success = true
	return nil
}
