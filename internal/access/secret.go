package access

import (
	"errors"

	"github.com/owlcms/video/internal/secret"
)

// The access tokens are kept so that they and their links can be copied again,
// so they are stored encrypted with the secret encryption of the OWLCMS
// programs (see internal/secret, an identical copy of the Control Panel's). Its key is
// a file of its own under ~/.owlcms, apart from the folder that holds the access
// file, so copying that folder (to send it for support, or in a backup) does not
// carry the key.

const keyFilename = "video-access.aes"

// encryptedPrefix starts every encrypted value.
const encryptedPrefix = secret.Prefix

// ErrKeyUnavailable means a stored secret cannot be read on this installation:
// the key file is missing, or the value was encrypted by another computer. The
// secret must be made again.
var ErrKeyUnavailable = errors.New("this token cannot be read on this computer: regenerate it to copy it")

// Option adjusts how a Service is opened.
type Option func(*Service)

// WithKeyFile sets the file holding the encryption key, created on first use.
// Without it the key is kept next to the access file, which is only meant for
// tests.
func WithKeyFile(path string) Option {
	return func(s *Service) { s.keyFile = path }
}

// DefaultKeyFile is ~/.owlcms/video-access.aes, the key file of an installation.
func DefaultKeyFile() (string, error) {
	return secret.KeyPath(keyFilename)
}

// seal encrypts plain, creating the key on first use.
func (s *Service) seal(plain string) (string, error) {
	key, err := secret.LoadKey(s.keyFile, true)
	if err != nil {
		return "", err
	}
	return secret.Seal(key, plain)
}

// open decrypts a value made by seal. It never creates a key.
func (s *Service) open(value string) (string, error) {
	key, err := secret.LoadKey(s.keyFile, false)
	if errors.Is(err, secret.ErrNoKey) {
		return "", ErrKeyUnavailable
	}
	if err != nil {
		return "", err
	}
	plain, err := secret.Open(key, value)
	if err != nil {
		return "", ErrKeyUnavailable
	}
	return plain, nil
}
