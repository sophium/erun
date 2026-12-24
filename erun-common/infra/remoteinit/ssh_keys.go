package remoteinit

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"os"

	"golang.org/x/crypto/ssh"
)

// GenerateSSHKey writes an unencrypted OpenSSH key pair without replacing existing files.
func GenerateSSHKey(path string, codeCommit bool) error {
	var key crypto.Signer
	var err error
	if codeCommit {
		key, err = rsa.GenerateKey(rand.Reader, 4096)
	} else {
		_, key, err = ed25519.GenerateKey(rand.Reader)
	}
	if err != nil {
		return err
	}
	private, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return err
	}
	public, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		return err
	}
	if err = writeNewKey(path, pem.EncodeToMemory(private), 0o600); err != nil {
		return err
	}
	if err = writeNewKey(path+".pub", ssh.MarshalAuthorizedKey(public), 0o644); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeNewKey(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
