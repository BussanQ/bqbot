package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

const providerMasterKeyFile = ".config.key"

func readProviderMasterKey(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("模型主密钥 .config.key 必须是普通文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("模型主密钥 .config.key 已变更，请重试")
	}
	if runtime.GOOS != "windows" && opened.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("请将模型主密钥 .config.key 的文件权限设为 0600")
	}
	key, err := io.ReadAll(io.LimitReader(f, 33))
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errors.New("模型主密钥无效，请恢复与 providers.json 配套的 .config.key")
	}
	return key, nil
}

func (s *Store) providerMasterKey(create bool) ([]byte, error) {
	path := filepath.Join(s.dir, providerMasterKeyFile)
	key, err := readProviderMasterKey(path)
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	if !create {
		return nil, errors.New("缺少模型主密钥，请恢复与 providers.json 配套的 .config.key")
	}

	tmp, err := os.CreateTemp(s.dir, ".config.key-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	master := make([]byte, 32)
	rand.Read(master)
	defer clear(master)
	if _, err = tmp.Write(master); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	// Publish a complete 0600 key. Concurrent first saves must use the same
	// winner and must never replace the key another store has encrypted with.
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return readProviderMasterKey(path)
}

func providerAEAD(master []byte) (cipher.AEAD, error) {
	if len(master) != 32 {
		return nil, errors.New("模型主密钥长度无效")
	}
	block, err := aes.NewCipher(master)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Store) sealProviderKey(f providerFile, p *savedProvider, key []byte) error {
	// When replacing a lost key, generating a new master is safe only if no
	// other local credential needs the original.
	needsOriginal := slices.ContainsFunc(f.Profiles, func(other savedProvider) bool {
		return other.ID != p.ID && other.LegacyVault == "" && len(other.Sealed) != 0
	})
	master, err := s.providerMasterKey(!needsOriginal)
	if err != nil {
		return err
	}
	defer clear(master)
	aead, err := providerAEAD(master)
	if err != nil {
		return err
	}
	p.Sealed = aead.Seal(nil, nil, key, p.binding())
	p.LegacyVault = ""
	return nil
}

// unlockProviderKey also reseals a legacy credential in memory. The caller
// commits the changed profile before reporting success or using the credential.
func (s *Store) unlockProviderKey(f providerFile, p *savedProvider) ([]byte, error) {
	var master []byte
	var err error
	legacy := p.LegacyVault != ""
	if legacy {
		master, err = s.legacyProviderKey(p.LegacyVault)
		if err != nil {
			return nil, errors.New("无法读取旧版模型主密钥，请解锁系统凭据库或在此连接中重新填写 API 密钥")
		}
	} else {
		master, err = s.providerMasterKey(false)
		if err != nil {
			return nil, err
		}
	}
	defer clear(master)
	aead, err := providerAEAD(master)
	if err != nil {
		return nil, err
	}
	key, err := aead.Open(nil, nil, p.Sealed, p.binding())
	if err != nil {
		return nil, errors.New("模型密钥解密失败，请检查主密钥或重新填写此连接的 API 密钥")
	}
	if legacy {
		if err := s.sealProviderKey(f, p, key); err != nil {
			clear(key)
			return nil, err
		}
	}
	return key, nil
}
