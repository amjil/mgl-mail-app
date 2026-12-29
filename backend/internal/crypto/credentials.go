package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrKeyNotFound       = errors.New("encryption key version not found")
	ErrInvalidCiphertext = errors.New("invalid encrypted credentials")
)

// Credentials holds plaintext mailbox auth secrets. They exist only briefly in memory before encryption and must never be logged or returned by APIs.
type Credentials struct {
	Password     string    `json:"password,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
}

type KeyRing struct {
	activeVersion int16
	aeads         map[int16]cipher.AEAD
}

// ParseKeyRing parses a key ring in the form "1:<base64-32B>,2:<base64-32B>".
func ParseKeyRing(raw string, activeVersion int16) (*KeyRing, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("empty credential key ring")
	}
	aeads := make(map[int16]cipher.AEAD)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid key entry format (expected version:base64)")
		}
		verNum, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || verNum <= 0 || verNum > 32767 {
			return nil, fmt.Errorf("invalid key version %q", parts[0])
		}
		keyBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[1]))
		if err != nil {
			keyBytes, err = base64.RawStdEncoding.DecodeString(strings.TrimSpace(parts[1]))
			if err != nil {
				return nil, fmt.Errorf("decode key version %d: %w", verNum, err)
			}
		}
		if len(keyBytes) != 32 {
			return nil, fmt.Errorf("key version %d must be 32 bytes (AES-256), got %d", verNum, len(keyBytes))
		}
		block, err := aes.NewCipher(keyBytes)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		aeads[int16(verNum)] = gcm
	}

	if _, ok := aeads[activeVersion]; !ok {
		return nil, fmt.Errorf("active key version %d not present in MGL_MAIL_CRED_KEYS", activeVersion)
	}
	return &KeyRing{
		activeVersion: activeVersion,
		aeads:         aeads,
	}, nil
}

func (kr *KeyRing) ActiveVersion() int16 {
	return kr.activeVersion
}

func (kr *KeyRing) NeedsRotation(version int16) bool {
	return version != kr.activeVersion
}

func buildAAD(userID, accountID uuid.UUID) []byte {
	return []byte(userID.String() + ":" + accountID.String())
}

func (kr *KeyRing) Encrypt(userID, accountID uuid.UUID, creds Credentials) ([]byte, int16, error) {
	gcm, ok := kr.aeads[kr.activeVersion]
	if !ok {
		return nil, 0, ErrKeyNotFound
	}
	plain, err := json.Marshal(creds)
	if err != nil {
		return nil, 0, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, 0, err
	}
	sealed := gcm.Seal(nonce, nonce, plain, buildAAD(userID, accountID))
	return sealed, kr.activeVersion, nil
}

func (kr *KeyRing) Decrypt(userID, accountID uuid.UUID, keyVersion int16, ciphertext []byte) (Credentials, error) {
	gcm, ok := kr.aeads[keyVersion]
	if !ok {
		return Credentials{}, ErrKeyNotFound
	}
	ns := gcm.NonceSize()
	if len(ciphertext) < ns+gcm.Overhead() {
		return Credentials{}, ErrInvalidCiphertext
	}
	nonce := ciphertext[:ns]
	enc := ciphertext[ns:]
	plain, err := gcm.Open(nil, nonce, enc, buildAAD(userID, accountID))
	if err != nil {
		return Credentials{}, ErrInvalidCiphertext
	}
	var creds Credentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return Credentials{}, ErrInvalidCiphertext
	}
	return creds, nil
}
