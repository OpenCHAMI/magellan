package bmc

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/openchami/magellan/pkg/secrets"
)

// RotateStoredAccount changes the stored login account's password and saves it
// only after a fresh authenticated account read succeeds. It has no recovery
// protocol: callers must retain the replacement password independently.
func RotateStoredAccount(endpoint, accountID, newPassword string, store secrets.SecretStore, insecure bool, caCert string, timeout time.Duration) error {
	if store == nil || endpoint == "" || accountID == "" || newPassword == "" {
		return fmt.Errorf("endpoint, account ID, password, and writable store are required")
	}
	if timeout <= 0 {
		return fmt.Errorf("rotation request timeout must be positive")
	}
	if _, static := store.(*secrets.StaticStore); static {
		return fmt.Errorf("rotation requires a persistent credential store")
	}
	storedCredential, err := store.GetSecretByID(endpoint)
	if err != nil {
		return fmt.Errorf("read exact BMC credential entry (no default fallback): %w", err)
	}
	creds, err := DecodeBMCCredentials(storedCredential)
	if err != nil {
		return fmt.Errorf("decode exact BMC credential entry: %w", err)
	}
	if creds.Username == "" || creds.Password == "" || creds.Password == newPassword {
		return fmt.Errorf("stored credentials must be nonempty and replacement password must differ")
	}
	client, err := connectWithCredentialsTimeout(endpoint, secrets.NewStaticStore(creds.Username, creds.Password), insecure, caCert, timeout)
	if err != nil {
		return fmt.Errorf("connect with current credential: %w", err)
	}
	defer client.Logout()
	account, err := ResolveCategoryItem(client, "Accounts", accountID)
	if err != nil {
		return fmt.Errorf("read target account: %w", err)
	}
	if asMap(account)["UserName"] != creds.Username {
		return fmt.Errorf("target account must match the stored login username")
	}
	payload, err := json.Marshal(map[string]string{"Password": newPassword})
	if err != nil {
		return err
	}
	if err := UpdateAccount(client, accountID, string(payload)); err != nil {
		return fmt.Errorf("redfish password PATCH returned an error; the BMC may still have applied the change, and the credential store is unchanged. Do not retry blindly: use independent administrator access to determine which password works, then repair the credential store if needed: %w", err)
	}
	updated := BMCCredentials{Username: creds.Username, Password: newPassword}
	verification, err := connectWithCredentialsTimeout(endpoint, secrets.NewStaticStore(updated.Username, updated.Password), insecure, caCert, timeout)
	if err != nil {
		return fmt.Errorf("bmc may have changed; new credential connection failed, store unchanged. Do not retry blindly: use independent administrator access to determine which password works, then repair the credential store if needed: %w", err)
	}
	defer verification.Logout()
	verified, err := ResolveCategoryItem(verification, "Accounts", accountID)
	if err != nil {
		return fmt.Errorf("bmc may have changed; authenticated account verification failed, store unchanged. Do not retry blindly: use independent administrator access to determine which password works, then repair the credential store if needed: %w", err)
	}
	if asMap(verified)["UserName"] != updated.Username {
		return fmt.Errorf("bmc may have changed; authenticated account verification failed, store unchanged. Do not retry blindly: use independent administrator access to determine which password works, then repair the credential store if needed")
	}
	value, err := json.Marshal(updated)
	if err != nil {
		return err
	}
	if err := store.StoreSecretByID(endpoint, string(value)); err != nil {
		return fmt.Errorf("bmc password changed but credential-store write failed; the store write may have succeeded. Do not retry blindly: use independent administrator access and the retained replacement password to verify the BMC and credential entry, then repair the store if needed: %w", err)
	}
	return nil
}
