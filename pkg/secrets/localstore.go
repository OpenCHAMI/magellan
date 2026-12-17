package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/rs/zerolog/log"
)

// Structure to store encrypted secrets in a JSON file
type LocalSecretStore struct {
	mu        sync.RWMutex
	masterKey []byte
	filename  string
	Secrets   map[string]string `json:"secrets"`
	saveFile  func(string, map[string]string) error
}

func NewLocalSecretStore(masterKeyHex, filename string, create bool) (*LocalSecretStore, error) {
	var secrets map[string]string

	masterKey, err := hex.DecodeString(masterKeyHex)
	if err != nil {
		return nil, fmt.Errorf("failed to generate masterkey from hex representation: %v", err)
	}

	if _, err := os.Stat(filename); os.IsNotExist(err) {
		if !create {
			return nil, fmt.Errorf("file %s does not exist", filename)
		}
		file, err := os.Create(filename)
		if err != nil {
			return nil, fmt.Errorf("failed to create file %s: %v", filename, err)
		}
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("failed to close file %s: %v", filename, err)
		}
		secrets = make(map[string]string)
		if err := SaveSecrets(filename, secrets); err != nil {
			return nil, fmt.Errorf("failed to initialize file %s: %v", filename, err)
		}
	}

	if secrets == nil {
		secrets, err = loadSecrets(filename)
		if err != nil {
			return nil, fmt.Errorf("failed to load secrets from file: %v", err)
		}
	}

	return &LocalSecretStore{
		masterKey: masterKey,
		filename:  filename,
		Secrets:   secrets,
		saveFile:  SaveSecrets,
	}, nil
}

// GenerateMasterKey creates a 32-byte random key and returns it as a hex string.
func GenerateMasterKey() (string, error) {
	key := make([]byte, 32) // 32 bytes for AES-256
	_, err := rand.Read(key)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(key), nil
}

// GetSecretByID decrypts the secret using the master key and returns it
func (l *LocalSecretStore) GetSecretByID(secretID string) (string, error) {
	l.mu.RLock()
	encrypted, exists := l.Secrets[secretID]
	l.mu.RUnlock()
	if !exists {
		return "", fmt.Errorf("no secret found for %s", secretID)
	}

	derivedKey := deriveAESKey(l.masterKey, secretID)
	return decryptAESGCM(derivedKey, encrypted)
}

// StoreSecretByID encrypts the secret using the master key and stores it in the JSON file
func (l *LocalSecretStore) StoreSecretByID(secretID, secret string) error {
	derivedKey := deriveAESKey(l.masterKey, secretID)
	encryptedSecret, err := encryptAESGCM(derivedKey, []byte(secret))
	if err != nil {
		return err
	}

	l.mu.Lock()
	updated := cloneSecrets(l.Secrets)
	updated[secretID] = encryptedSecret
	err = l.save(updated)
	if err == nil {
		l.Secrets = updated
	}
	l.mu.Unlock()
	return err
}

// ListSecretIDs copies identifiers without decrypting or exposing values.
func (l *LocalSecretStore) ListSecretIDs() ([]string, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	ids := make([]string, 0, len(l.Secrets))
	for id := range l.Secrets {
		ids = append(ids, id)
	}
	return ids, nil
}

// ListSecrets returns a copy of secret IDs to secrets stored in memory.
func (l *LocalSecretStore) ListSecrets() (map[string]string, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	secretsCopy := make(map[string]string)
	for key, value := range l.Secrets {
		secretsCopy[key] = value
	}
	return secretsCopy, nil
}

// RemoveSecretByID removes the specified secretID stored locally
func (l *LocalSecretStore) RemoveSecretByID(secretID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.Secrets[secretID]; !exists {
		return fmt.Errorf("no secret found for %s", secretID)
	}
	updated := cloneSecrets(l.Secrets)
	delete(updated, secretID)
	if err := l.save(updated); err != nil {
		return err
	}
	l.Secrets = updated
	return nil
}

func cloneSecrets(source map[string]string) map[string]string {
	clone := make(map[string]string, len(source))
	for id, value := range source {
		clone[id] = value
	}
	return clone
}

func (l *LocalSecretStore) save(secrets map[string]string) error {
	if l.saveFile != nil {
		return l.saveFile(l.filename, secrets)
	}
	return SaveSecrets(l.filename, secrets)
}

// openStore tries to create or open the LocalSecretStore based on the environment
// variable MASTER_KEY. If not found, it prints an error.
func OpenStore(filename string) (SecretStore, error) {
	if filename == "" {
		return nil, fmt.Errorf("path to secret store required")
	}

	masterKey := os.Getenv("MASTER_KEY")
	if masterKey == "" {
		return nil, fmt.Errorf("MASTER_KEY environment variable not set")
	}

	store, err := NewLocalSecretStore(masterKey, filename, true)
	if err != nil {
		return nil, fmt.Errorf("failed to create new local secret store: %v", err)
	}
	return store, nil
}

// Saves secrets back to the JSON file
func SaveSecrets(jsonFile string, store map[string]string) error {
	directory := filepath.Dir(jsonFile)
	mode := os.FileMode(0600)
	if info, err := os.Stat(jsonFile); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(directory, "."+filepath.Base(jsonFile)+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(store); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, jsonFile)
}

// Loads the secrets JSON file
func loadSecrets(jsonFile string) (map[string]string, error) {
	file, err := os.Open(jsonFile)
	if err != nil {
		return nil, fmt.Errorf("could not open credential store file %s: %v", jsonFile, err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Warn().
				Err(err).
				Str("path", jsonFile).
				Msg("could not close file")
		}
	}()

	store := make(map[string]string)
	decoder := json.NewDecoder(file)
	err = decoder.Decode(&store)
	if err != nil {
		return nil, fmt.Errorf("could not decode credential store (check MASTER_KEY): %v", err)
	}
	return store, err
}
