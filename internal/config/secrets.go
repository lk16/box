package config

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/lk16/box/internal/fail"
)

// Secret is one environment variable the sandbox gets, and the one host its value may be sent to.
type Secret struct {
	Name string
	Host string
	// Header is the one header sbx puts the value in, or nothing to leave sbx its own defaults.
	Header string
}

// SecretValue is one declared secret, and the value this machine holds for it.
type SecretValue struct {
	Secret Secret
	Value  string
}

// environmentName is what a shell accepts as a variable name, which is what sbx puts the placeholder in.
var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// headerName is an HTTP field name, the RFC 9110 token sbx takes for --header.
var headerName = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

// quotes are what docker --env-file would keep as part of a value, so box refuses the line instead.
const quotes = "\"'"

// secretKeys are the two fields the object form of a declared secret may hold, and the only ones box reads.
var secretKeys = []string{SecretHostKey, SecretHeaderKey}

// ToSecret takes one declared secret, rejecting a name, host or header box could never send a value to.
func ToSecret(name, host, header string) (Secret, error) {
	if !environmentName.MatchString(name) {
		return Secret{}, fail.Errorf("%s name %s is not a valid environment variable name", SecretHosts, name)
	}
	// The sbx proxy owns the Claude API host and replaces any custom secret sent to it, so neither could work.
	if name == SecretEnv {
		return Secret{}, fail.Errorf("%s cannot name %s, since the sbx proxy replaces any custom secret for %s", SecretHosts, SecretEnv, SecretHost)
	}
	if host == "" {
		return Secret{}, fail.Errorf("%s gives %s no host, so there is nowhere its value may go", SecretHosts, name)
	}
	if host == SecretHost {
		return Secret{}, fail.Errorf("%s cannot name %s, since the sbx proxy replaces any custom secret for it", SecretHosts, SecretHost)
	}
	if header != "" && !headerName.MatchString(header) {
		return Secret{}, fail.Errorf("%s gives %s a %s that is not an HTTP header name: %s", SecretHosts, name, SecretHeaderKey, header)
	}
	return Secret{Name: name, Host: host, Header: header}, nil
}

// secretText reads one field of a secret's object form, which sbx takes as it is spelled or not at all.
func secretText(name string, declaration map[string]json.RawMessage, key string) (string, error) {
	raw, given := declaration[key]
	if !given {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return "", fail.Errorf("%s gives %s %s %s, where text belongs", SecretHosts, name, key, typeName(raw))
	}
	return text, nil
}

// rejectUnknownSecretKeys refuses a declaration holding a field box would silently ignore.
func rejectUnknownSecretKeys(name string, declaration map[string]json.RawMessage) error {
	var unknown []string
	for key := range declaration {
		if !slices.Contains(secretKeys, key) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fail.Errorf("%s gives %s unknown keys: %s", SecretHosts, name, strings.Join(unknown, ", "))
}

// toDeclaredSecret reads one secret_hosts value, which is either the host itself or an object naming it.
func toDeclaredSecret(name string, raw json.RawMessage) (Secret, error) {
	declaration, isObject := asObject(raw)
	// A host on its own leaves sbx the headers it swaps a secret into by default.
	if !isObject {
		host, err := asText(ConfigFile, SecretHosts+" "+name, raw)
		if err != nil {
			return Secret{}, err
		}
		return ToSecret(name, host, "")
	}
	if err := rejectUnknownSecretKeys(name, declaration); err != nil {
		return Secret{}, err
	}
	host, err := secretText(name, declaration, SecretHostKey)
	if err != nil {
		return Secret{}, err
	}
	header, err := secretText(name, declaration, SecretHeaderKey)
	if err != nil {
		return Secret{}, err
	}
	if _, given := declaration[SecretHeaderKey]; given && header == "" {
		return Secret{}, fail.Errorf("%s gives %s an empty %s, which names no header", SecretHosts, name, SecretHeaderKey)
	}
	return ToSecret(name, host, header)
}

// ToSecrets normalises the secret_hosts value into the variables the sandbox gets, and where each may go.
func ToSecrets(raw json.RawMessage) ([]Secret, error) {
	if raw == nil {
		return nil, nil
	}
	object, ok := asObject(raw)
	if !ok {
		return nil, fail.Errorf("%s must be a JSON object of name to %s", SecretHosts, SecretShape)
	}
	secrets := make([]Secret, 0, len(object))
	for _, name := range sortedKeys(object) {
		secret, err := toDeclaredSecret(name, object[name])
		if err != nil {
			return nil, err
		}
		secrets = append(secrets, secret)
	}
	return secrets, nil
}

// isQuoted says whether a value is wrapped in matching quotes, which docker would keep as part of it.
func isQuoted(value string) bool {
	if len(value) < 2 || !strings.ContainsRune(quotes, rune(value[0])) {
		return false
	}
	return value[0] == value[len(value)-1]
}

// ParseSecretsFile reads NAME=value lines the way docker --env-file does, so one file serves both.
func ParseSecretsFile(path, contents string) (Pairs, error) {
	var values Pairs
	for number, line := range lines(contents) {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, "=")
		if !found {
			return nil, fail.Errorf("%s line %d is not NAME=value", path, number+1)
		}
		// An invalid name is what "export NAME=" and a space around the = come out as.
		if !environmentName.MatchString(name) {
			return nil, fail.Errorf("%s line %d does not start with a variable name", path, number+1)
		}
		if isQuoted(value) {
			return nil, fail.Errorf("%s line %d quotes its value, which docker would keep", path, number+1)
		}
		values = append(values, Pair{Name: name, Value: value})
	}
	return values, nil
}

// lines splits a file the way a reader of text does, so a file saved on Windows reads the same.
func lines(contents string) []string {
	unified := strings.ReplaceAll(strings.ReplaceAll(contents, "\r\n", "\n"), "\r", "\n")
	return strings.Split(strings.TrimSuffix(unified, "\n"), "\n")
}

// ReadSecretsFile reads the values behind the declared secrets, which box never prints.
func ReadSecretsFile(path string) (Pairs, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, fail.Errorf("secrets file %s does not exist", path)
	}
	return ParseSecretsFile(path, string(contents))
}

// ReadSecretValues gives every declared secret this machine's value for it, and nothing else that file holds.
func ReadSecretValues(secrets []Secret, secretsFile string) ([]SecretValue, error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	if secretsFile == "" {
		return nil, fail.Errorf(SecretsFileHelp, ConfigFile)
	}
	path := ResolvePath(secretsFile)
	values, err := ReadSecretsFile(path)
	if err != nil {
		return nil, err
	}
	stored := make([]SecretValue, 0, len(secrets))
	for _, secret := range secrets {
		value := values.Get(secret.Name)
		if value == "" {
			return nil, fail.Errorf("%s has no value for %s, which %s declares", path, secret.Name, ConfigFile)
		}
		stored = append(stored, SecretValue{Secret: secret, Value: value})
	}
	return stored, nil
}
