package mfa

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

const (
	keyFile = "mfa-key"
	keyLen  = 32
)

// ErrOpen indica segredo cifrado com outra chave (banco de outro servidor) ou alterado.
var ErrOpen = errors.New("mfa: o segredo não abre com a chave deste servidor")

// Box cifra os segredos com AES-256-GCM.
type Box struct{ aead cipher.AEAD }

// NewBox monta a cifra com a chave de 32 bytes.
func NewBox(key []byte) (*Box, error) {
	if len(key) != keyLen {
		return nil, errors.New("mfa: a chave precisa ter 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	return &Box{aead}, err
}

// owner amarra o segredo à pessoa: copiado para outra linha do banco, ele não abre.
func owner(userID int64) []byte { return []byte("pmo-si/mfa/" + strconv.FormatInt(userID, 10)) }

// Seal cifra: nonce (12) + segredo (20) + autenticação (16).
func (b *Box) Seal(userID int64, secret []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, secret, owner(userID)), nil
}

// Open decifra o segredo da pessoa.
func (b *Box) Open(userID int64, enc []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(enc) < n {
		return nil, ErrOpen
	}
	secret, err := b.aead.Open(nil, enc[:n], enc[n:], owner(userID))
	if err != nil {
		return nil, ErrOpen
	}
	return secret, nil
}

// LoadBox lê a chave da pasta de segredos e a cria no primeiro uso (created = true).
// Quem chama já conferiu a pasta com sso.CheckDir.
func LoadBox(dir string) (box *Box, created bool, err error) {
	path := filepath.Join(dir, keyFile)
	key, err := readKey(path)
	if errors.Is(err, os.ErrNotExist) {
		if created, err = createKey(dir, path); err != nil {
			return nil, false, fmt.Errorf("chave do MFA: %w", err)
		}
		key, err = readKey(path)
	}
	if err != nil {
		return nil, false, fmt.Errorf("chave do MFA: %w", err)
	}
	box, err = NewBox(key)
	return box, created, err
}

func readKey(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("o arquivo pode ser lido por outros usuários; use chmod 600")
	}
	return io.ReadAll(io.LimitReader(f, keyLen+1)) // NewBox recusa tamanho diferente
}

// createKey grava a chave de uma vez e nunca troca uma que já exista: Link falha se o nome estiver em uso.
func createKey(dir, path string) (bool, error) {
	key := make([]byte, keyLen)
	if _, err := rand.Read(key); err != nil {
		return false, err
	}
	f, err := os.CreateTemp(dir, keyFile+"-*") // criado com 0600
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(key)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return false, err
	}
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		return false, nil // outro processo criou primeiro: vale a dele
	}
	return err == nil, err
}
