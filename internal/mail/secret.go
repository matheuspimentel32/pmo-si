package mail

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// O segredo fica num arquivo de PMO_SECRETS_DIR, como o do login (internal/sso), com outro prefixo. O nome
// leva a hora gravada no banco: num banco restaurado, o arquivo não existe e a tela pede o segredo de novo.
const secretPrefix = "mail-secret-"

func secretPath(dir string, setAt time.Time) string {
	return filepath.Join(dir, fmt.Sprintf("%s%d", secretPrefix, setAt.UnixMicro()))
}

func writeSecret(dir string, setAt time.Time, secret string) error {
	path := secretPath(dir, setAt)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(secret)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

// readSecret devolve vazio, sem erro, quando o arquivo não existe.
func readSecret(dir string, setAt *time.Time) (string, error) {
	if setAt == nil {
		return "", nil
	}
	f, err := os.Open(secretPath(dir, *setAt))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
		return "", errors.New("o arquivo do segredo do e-mail pode ser lido por outros usuários; use chmod 600")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSecret))
	return string(b), err
}

// removeOldSecrets apaga os segredos anteriores do e-mail.
func removeOldSecrets(dir string, keep time.Time) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	current := filepath.Base(secretPath(dir, keep))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), secretPrefix) && e.Name() != current {
			err = errors.Join(err, os.Remove(filepath.Join(dir, e.Name())))
		}
	}
	return err
}
