package provider

// SSHKeyInfo represents an SSH public key registered with a cloud provider.
type SSHKeyInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Created bool   `json:"created"`
}
