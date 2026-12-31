package keystore

import (
	"lrssh/internal/i18n"
	"os"
	"path/filepath"
	"strings"

	"lrssh/internal/proc"
)

// SaveEncrypted 以 DPAPI 加密 plaintext 後寫入 path（權限 0600）。
func SaveEncrypted(path string, plaintext []byte) error {
	enc, err := protect(plaintext)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return os.WriteFile(path, enc, 0o600)
}

// LoadDecrypted 讀取並以 DPAPI 解密 path 的內容。
func LoadDecrypted(path string) ([]byte, error) {
	enc, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return unprotect(enc)
}

// GenerateEd25519 以原生 ssh-keygen 產生一對 ed25519 金鑰（空通關密語），
// 回傳私鑰（OpenSSH 格式）與公鑰內容。
func GenerateEd25519(sshKeygenPath, comment string) (priv, pub []byte, err error) {
	dir, err := os.MkdirTemp("", "lrssh-keygen-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)

	kf := filepath.Join(dir, "k")
	out, err := proc.Command(sshKeygenPath, "-t", "ed25519", "-N", "", "-C", comment, "-f", kf).CombinedOutput()
	if err != nil {
		return nil, nil, i18n.Errorf("ssh-keygen 失敗: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if priv, err = os.ReadFile(kf); err != nil {
		return nil, nil, err
	}
	if pub, err = os.ReadFile(kf + ".pub"); err != nil {
		return nil, nil, err
	}
	return priv, pub, nil
}

// AuthorizedKeysLine 依公鑰組出 B 端 authorized_keys 行（最小權限：僅可做 port-forward）。
//   - restrict 不會禁止執行指令，故以 command= 把任何指令換成 false。
//   - port-forwarding 也允許 -L（由 A 連進 B 的內部服務），故以 permitopen 限到一個無用的位址。
//
// 通道以 ssh -N -R 建立，兩者都不影響。（permitopen 不可寫 "none"，會導致認證失敗。）
func AuthorizedKeysLine(pub []byte) string {
	return `restrict,port-forwarding,permitopen="localhost:1",command="/usr/bin/false" ` + strings.TrimSpace(string(pub))
}

// PublicFromPrivate 由私鑰內容還原公鑰（ssh-keygen -y），用於 .pub 遺失時復原。
func PublicFromPrivate(sshKeygenPath string, priv []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "lrssh-pub-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	kf := filepath.Join(dir, "k")
	if err := os.WriteFile(kf, priv, 0o600); err != nil {
		return nil, err
	}
	out, err := proc.Command(sshKeygenPath, "-y", "-f", kf).Output()
	if err != nil {
		return nil, i18n.Errorf("ssh-keygen -y 失敗: %v", err)
	}
	return out, nil
}
