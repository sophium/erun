//go:build darwin && cgo

package registry

import (
	"encoding/json"

	"github.com/docker/docker-credential-helpers/osxkeychain"
)

func init() {
	readNativeDockerCredential = func(server string) ([]byte, error) {
		username, secret, err := (osxkeychain.Osxkeychain{}).Get(server)
		if err != nil {
			return nil, err
		}
		return json.Marshal(RegistryBasicAuth{Username: username, Secret: secret})
	}
}
