package sso

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const secretPrefix = "entra-secret-"

// CheckDir confere a pasta dos segredos: caminho completo e acesso só do usuário do processo.
func CheckDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("PMO_SECRETS_DIR precisa ser o caminho completo de uma pasta fora do repositório")
	}
	st, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("PMO_SECRETS_DIR: %w", err)
	}
	if !st.IsDir() || st.Mode().Perm()&0o077 != 0 {
		return errors.New("PMO_SECRETS_DIR precisa ser uma pasta só do usuário do servidor (chmod 700)")
	}
	return nil
}

// O nome do arquivo leva a hora gravada no banco. Assim banco e arquivo nunca ficam trocados:
// num banco restaurado, o arquivo daquela hora não existe e a tela pede o segredo de novo.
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
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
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
		return "", errors.New("o arquivo do segredo do Entra ID pode ser lido por outros usuários; use chmod 600")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSecret))
	return string(b), err
}

// removeOldSecrets apaga os segredos anteriores.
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
