// Package policy records the privileges the host grants to specific plugins.
// A manifest requests access, but cannot grant itself a privileged operation.
package policy

type Login struct {
	PluginID, ID, Start, Finish string
	Redirect                    bool
	ReadAccount                 bool
}

// LoginMethods returns a copy in display order. IDs must be unique because
// the browser uses the method ID to route a returning login.
func LoginMethods() []Login {
	return []Login{
		{PluginID: "@nexus-terminal/oidc", ID: "oidc", Start: "start", Finish: "finish", Redirect: true},
		{PluginID: "@nexus-terminal/passkey", ID: "passkey", Start: "options", Finish: "verify", ReadAccount: true},
	}
}

func LoginFor(pluginID string) (Login, bool) {
	for _, grant := range LoginMethods() {
		if grant.PluginID == pluginID {
			return grant, true
		}
	}
	return Login{}, false
}

// The caller still has to declare a dependency. These RPCs additionally
// require an explicit grant, independent of who requested installation.
func AllowsRPC(caller, provider, method string) bool {
	if provider == "@nexus-terminal/credentials" {
		switch method {
		case "resolve":
			return caller == "@nexus-terminal/connections" || caller == "@nexus-terminal/remote-desktop"
		case "connections.references":
			return caller == "@nexus-terminal/connections"
		}
	}
	return true
}

// VaultStorage contains installation-bound ciphertext. It requires re-sealing
// before it can be used on a different installation.
const VaultStorage = "@nexus-terminal/credentials"

// PortableStorage is an export grant, independent of login and RPC access.
// Installing a plugin alone must never opt its data into portable archives.
func PortableStorage() []string {
	return []string{VaultStorage, "@nexus-terminal/connections", "@nexus-terminal/file-manager", "@nexus-terminal/remote-desktop", "@nexus-terminal/workspace"}
}
