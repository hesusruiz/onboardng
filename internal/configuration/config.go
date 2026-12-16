package configuration

import (
	"encoding/json"
	"fmt"
)

// EnvConfig holds the configuration for a specific environment.
type EnvConfig struct {

	// The directory where the generated frontend will be placed.
	DestDir string `yaml:"dest_dir"`
	// The directory where the source code for the frontend is located.
	SrcDir string `yaml:"src_dir"`
	// The name of the application.
	AppName string `yaml:"app_name"`

	// The runtime environment.
	Runtime RuntimeEnv

	// The decrypted AGE secret key used for decryption of embedded files.
	// This is not stored in the YAML config file.
	AgeSecretKey string `yaml:"-" json:"-"`

	// Whether the environment is in debug mode.
	Debug bool `yaml:"debug"`

	// The DID key of the issuer.
	MyDidkey string `yaml:"mydidkey,omitempty"`

	// The url of this app externally visible.
	AppURL string `yaml:"appURL,omitempty"`

	// The path to the private key file corresponding to the didKey, which must be placed in a secure place.
	PrivateKeyFile string `yaml:"privateKeyFile,omitempty"`
	PrivateKey     string `yaml:"privateKey,omitempty" json:"-"`

	// The path to the machine credential file, which must be placed in a secure place.
	MachineCredentialFile string `yaml:"machineCredentialFile,omitempty"`
	MachineCredential     string `yaml:"machineCredential,omitempty" json:"-"`

	// The Marketplace configuration
	Marketplace MarketplaceConfig `yaml:"marketplace"`

	// The verifier configuration.
	Verifier VerifierConfig `yaml:"verifier"`
	// The issuer configuration.
	Issuer IssuerConfig `yaml:"issuer"`
	// The wallet configuration.
	Wallet WalletConfig `yaml:"wallet"`
	// The TMForum configuration.
	TMForum TMForumConfig `yaml:"tmforum"`
	// The mail configuration.
	Mail MailConfig `yaml:"mail"`

	// The features configuration.
	Features Features `yaml:"features"`
}

// Features defines a set of feature flags which may depend on the environment at a given time
type Features struct {
	CredentialIssuancePathOld string   `yaml:"credentialIssuancePathOld"`
	TMFServerEnabled          bool     `yaml:"tmfServerEnabled"`
	DirectIssuance            bool     `yaml:"directIssuance"`
	DisableAuth               bool     `yaml:"disableAuth"`
	TestEmails                []string `yaml:"testEmails"`
}

type RuntimeEnv string

const (
	Development    RuntimeEnv = "dev"
	Preproduction  RuntimeEnv = "pre"
	Preproduction2 RuntimeEnv = "pre2"
	Production     RuntimeEnv = "pro"
)

func (r RuntimeEnv) String() string {
	switch r {
	case Development:
		return "SBX"
	case Preproduction:
		return "DEV"
	case Preproduction2:
		return "DEV2"
	case Production:
		return "PRO"
	}

	return ""
}

func (r RuntimeEnv) IsDevelopment() bool {
	return r == Development
}

func (r RuntimeEnv) IsPreproduction() bool {
	return r == Preproduction || r == Preproduction2
}

func (r RuntimeEnv) IsProduction() bool {
	return r == Production
}

func (e *EnvConfig) String() string {

	buf, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return "error formatting"
	}
	return fmt.Sprint(string(buf))
}

type MarketplaceConfig struct {
	URL string `yaml:"url,omitempty"`
}

type VerifierConfig struct {
	URL           string `yaml:"url,omitempty"`
	TokenEndpoint string `yaml:"token_endpoint,omitempty"`
}

type IssuerConfig struct {
	CredentialIssuancePath string `yaml:"credentialIssuancePath,omitempty"`
}

type TMForumConfig struct {
	BaseURL string `yaml:"baseUrl,omitempty"`
}

type WalletConfig struct {
	CredentialIssuanceCallback string `yaml:"credentialIssuanceCallback,omitempty"`
}

type MailConfig struct {
	AgeSecretKey       string   `yaml:"-" json:"-"`
	OnboardTeamEmail   []string `yaml:"onboard_team_email"`
	IssuerTeamEmail    []string `yaml:"issuer_team_email"`
	CCTeamEmail        []string `yaml:"cc_list_email"`
	TestRecipientEmail string   `yaml:"test_recipient_email"`
	SMTP               SMTPConfig
	TemplateDir        string `yaml:"template_dir,omitempty"`
}

type SMTPConfig struct {
	Enabled      bool   `json:"enabled,omitempty" yaml:"enabled"`
	Host         string `json:"host,omitempty" yaml:"host"`
	Port         int    `json:"port,omitempty" yaml:"port"`
	TLS          bool   `json:"tls,omitempty" yaml:"tls"`
	Username     string `json:"username,omitempty" yaml:"username"`
	PasswordFile string `json:"passwordFile,omitempty" yaml:"passwordFile"`
	Password     string `json:"-" yaml:"password"`
}
