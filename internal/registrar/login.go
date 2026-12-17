package registrar

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "tldx"
	keyringUser    = "cloudflare"
)

type Login struct {
	Token   string `json:"token"`
	Account string `json:"account"`
}

func SaveLogin(l Login) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := keyring.Set(keyringService, keyringUser, string(data)); err != nil {
		return fmt.Errorf("could not save to the system password store (%w): set %s and %s instead", err, TokenEnv, AccountEnv)
	}
	return nil
}

func LoadLogin() (Login, bool, error) {
	data, err := keyring.Get(keyringService, keyringUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return Login{}, false, nil
	}
	if err != nil {
		return Login{}, false, fmt.Errorf("could not read the system password store (%w): set %s and %s instead", err, TokenEnv, AccountEnv)
	}
	var l Login
	if json.Unmarshal([]byte(data), &l) != nil || l.Token == "" || l.Account == "" {
		return Login{}, false, errors.New(`the saved Cloudflare login cannot be read: run "tldx login cloudflare" again`)
	}
	return l, true, nil
}

func DeleteLogin() (bool, error) {
	err := keyring.Delete(keyringService, keyringUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
