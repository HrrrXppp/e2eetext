package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadEnvFilesFindsRepoRoot(t *testing.T) {
	root := t.TempDir()
	envPath := filepath.Join(root, ".env")
	if err := os.WriteFile(envPath, []byte("SERVER_ADDR=:9090\n"), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}

	nested := filepath.Join(root, "server", "cmd", "messenger")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	t.Chdir(nested)
	os.Unsetenv("SERVER_ADDR")

	loadEnvFiles()

	if got := os.Getenv("SERVER_ADDR"); got != ":9090" {
		t.Fatalf("SERVER_ADDR = %q, want :9090", got)
	}
}

func TestLoadReadsOAuthCredentials(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	configContents := `{
  "oauth_credentials": {
    "google": {
      "client_id": "test-client-id",
      "client_secret": "test-client-secret"
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")
	os.Unsetenv("SERVER_ADDR")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	credential, ok := cfg.OAuthForProvider("google")
	if !ok {
		t.Fatal("OAuthForProvider(google) = false, want true")
	}
	if credential.ClientID != "test-client-id" {
		t.Errorf("ClientID = %q, want test-client-id", credential.ClientID)
	}
	if credential.ClientSecret != "test-client-secret" {
		t.Errorf("ClientSecret = %q, want test-client-secret", credential.ClientSecret)
	}
}

func TestLoadRequiresDatabaseURL(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"oauth_credentials":{"google":{"client_id":"id","client_secret":"secret"}}}`), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Fatalf("Load() error = %v, want DATABASE_URL is required", err)
	}
}

func TestLoadRequiresConfigPath(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")
	os.Unsetenv("CONFIG_PATH")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "CONFIG_PATH is required") {
		t.Fatalf("Load() error = %v, want CONFIG_PATH is required", err)
	}
}

func TestLoadRejectsMissingOAuthCredentials(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"oauth_credentials":{}}`), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "oauth_credentials is required") {
		t.Fatalf("Load() error = %v, want oauth_credentials is required", err)
	}
}

func TestLoadRejectsMissingClientID(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	configContents := `{
  "oauth_credentials": {
    "google": {
      "client_secret": "test-client-secret"
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "client_id is required") {
		t.Fatalf("Load() error = %v, want client_id is required", err)
	}
}

func TestOAuthForProviderMissingSecret(t *testing.T) {
	_, err := normalizeOAuthCredentials(map[string]OAuthCredential{
		"google": {ClientID: "id-only"},
	})
	if err == nil || !strings.Contains(err.Error(), "client_secret") || !strings.Contains(err.Error(), "is required") {
		t.Fatalf("normalizeOAuthCredentials() error = %v, want client_secret ... is required", err)
	}
}

func TestOAuthForProviderAllowsPrivateKeyJWTInsteadOfSecret(t *testing.T) {
	credentials, err := normalizeOAuthCredentials(map[string]OAuthCredential{
		"apple": {
			ClientID:                "id-only",
			PrivateKeyJWTIssuer:     "team-id",
			PrivateKeyJWTKeyID:      "key-id",
			PrivateKeyJWTPrivateKey: "-----BEGIN EC PRIVATE KEY-----\nfake\n-----END EC PRIVATE KEY-----",
		},
	})
	if err != nil {
		t.Fatalf("normalizeOAuthCredentials() error = %v, want nil", err)
	}
	if _, ok := credentials["apple"]; !ok {
		t.Fatalf("normalizeOAuthCredentials() missing apple credential")
	}
}

func TestOAuthForProviderRequiresIssuerWithPrivateKeyJWT(t *testing.T) {
	_, err := normalizeOAuthCredentials(map[string]OAuthCredential{
		"apple": {
			ClientID:                "id-only",
			PrivateKeyJWTKeyID:      "key-id",
			PrivateKeyJWTPrivateKey: "-----BEGIN EC PRIVATE KEY-----\nfake\n-----END EC PRIVATE KEY-----",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "private_key_jwt_issuer is required") {
		t.Fatalf("normalizeOAuthCredentials() error = %v, want private_key_jwt_issuer is required", err)
	}
}

func TestOAuthForProviderRequiresKeyIDWithPrivateKeyJWT(t *testing.T) {
	_, err := normalizeOAuthCredentials(map[string]OAuthCredential{
		"apple": {
			ClientID:                "id-only",
			PrivateKeyJWTIssuer:     "team-id",
			PrivateKeyJWTPrivateKey: "-----BEGIN EC PRIVATE KEY-----\nfake\n-----END EC PRIVATE KEY-----",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "private_key_jwt_key_id is required") {
		t.Fatalf("normalizeOAuthCredentials() error = %v, want private_key_jwt_key_id is required", err)
	}
}

func TestOAuthForProviderRejectsUnsupportedAlgorithm(t *testing.T) {
	_, err := normalizeOAuthCredentials(map[string]OAuthCredential{
		"apple": {
			ClientID:                "id-only",
			PrivateKeyJWTIssuer:     "team-id",
			PrivateKeyJWTKeyID:      "key-id",
			PrivateKeyJWTAlgorithm:  "RS256",
			PrivateKeyJWTPrivateKey: "-----BEGIN EC PRIVATE KEY-----\nfake\n-----END EC PRIVATE KEY-----",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "private_key_jwt_algorithm") || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("normalizeOAuthCredentials() error = %v, want private_key_jwt_algorithm ... not supported", err)
	}
}

func TestNormalizeRateLimitsFillsOmittedClasses(t *testing.T) {
	got := normalizeRateLimits(fileRateLimits{
		Auth: &RateLimitConfig{RequestsPerMinute: 5, Burst: 2},
	})

	if got.Auth != (RateLimitConfig{RequestsPerMinute: 5, Burst: 2}) {
		t.Fatalf("Auth = %+v, want the explicitly configured value preserved", got.Auth)
	}

	defaults := defaultRateLimits()
	for name, class := range map[string]RateLimitConfig{
		"Search":  got.Search,
		"Message": got.Message,
		"Default": got.Default,
		"WS":      got.WS,
	} {
		want := map[string]RateLimitConfig{
			"Search":  defaults.Search,
			"Message": defaults.Message,
			"Default": defaults.Default,
			"WS":      defaults.WS,
		}[name]
		if class != want {
			t.Errorf("%s = %+v, want default %+v", name, class, want)
		}
	}
}

func TestNormalizeRateLimitsAllowsExplicitlyDisablingAClass(t *testing.T) {
	got := normalizeRateLimits(fileRateLimits{
		WS: &RateLimitConfig{RequestsPerMinute: 0, Burst: 0},
	})

	if got.WS != (RateLimitConfig{}) {
		t.Fatalf("WS = %+v, want the explicit zero (disabled) value preserved, not the default", got.WS)
	}
}

func TestLoadAppliesDefaultRateLimitsWhenOmitted(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	configContents := `{
  "oauth_credentials": {
    "google": {
      "client_id": "test-client-id",
      "client_secret": "test-client-secret"
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.RateLimits != defaultRateLimits() {
		t.Fatalf("RateLimits = %+v, want built-in defaults %+v", cfg.RateLimits, defaultRateLimits())
	}
}

func TestLoadHonorsConfiguredRateLimits(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	configContents := `{
  "oauth_credentials": {
    "google": {
      "client_id": "test-client-id",
      "client_secret": "test-client-secret"
    }
  },
  "rate_limits": {
    "auth": {"requests_per_minute": 5, "burst": 2}
  }
}`
	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.RateLimits.Auth != (RateLimitConfig{RequestsPerMinute: 5, Burst: 2}) {
		t.Fatalf("RateLimits.Auth = %+v, want the configured override", cfg.RateLimits.Auth)
	}
	if cfg.RateLimits.Search != defaultRateLimits().Search {
		t.Fatalf("RateLimits.Search = %+v, want the default since config.json didn't set it", cfg.RateLimits.Search)
	}
}

func TestLoadDisablesClassWithExplicitZero(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	configContents := `{
  "oauth_credentials": {
    "google": {
      "client_id": "test-client-id",
      "client_secret": "test-client-secret"
    }
  },
  "rate_limits": {
    "ws": {"requests_per_minute": 0, "burst": 0}
  }
}`
	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.RateLimits.WS != (RateLimitConfig{}) {
		t.Fatalf("RateLimits.WS = %+v, want zero (disabled) since config.json explicitly set it to 0", cfg.RateLimits.WS)
	}
	if cfg.RateLimits.Auth != defaultRateLimits().Auth {
		t.Fatalf("RateLimits.Auth = %+v, want the default since config.json didn't set it", cfg.RateLimits.Auth)
	}
}

func TestLoadDefaultsSitemapWhenOmitted(t *testing.T) {
	cfg := loadTestConfig(t, `{
  "oauth_credentials": {
    "google": {"client_id": "id", "client_secret": "secret"}
  }
}`)
	if !sameStrings(cfg.Sitemap.Hosts, DefaultSitemap().Hosts) || !sameStrings(cfg.Sitemap.Paths, DefaultSitemap().Paths) {
		t.Fatalf("Sitemap = %+v, want default", cfg.Sitemap)
	}
}

func TestLoadReadsSitemap(t *testing.T) {
	cfg := loadTestConfig(t, `{
  "oauth_credentials": {
    "google": {"client_id": "id", "client_secret": "secret"}
  },
  "sitemap": {
    "hosts": ["Example.COM.", "example.io"],
    "paths": ["/", "/privacy", "/terms", "/roadmap"]
  }
}`)
	if !sameStrings(cfg.Sitemap.Hosts, []string{"example.com", "example.io"}) {
		t.Fatalf("Hosts = %#v", cfg.Sitemap.Hosts)
	}
	if cfg.Sitemap.CanonicalHost() != "example.com" {
		t.Fatalf("CanonicalHost = %q", cfg.Sitemap.CanonicalHost())
	}
	if !sameStrings(cfg.Sitemap.Paths, []string{
		"/", "/privacy", "/terms", "/roadmap", "/encryption", "/guides",
		"/guides/what-the-server-can-see",
		"/guides/chat-keys",
		"/guides/disappearing-messages",
		"/guides/identity-backup",
		"/guides/who-you-are-talking-to",
		"/contact",
	}) {
		t.Fatalf("Paths = %#v", cfg.Sitemap.Paths)
	}
}

func TestLoadRejectsSitemapHostWithScheme(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	contents := `{
  "oauth_credentials": {"google": {"client_id": "id", "client_secret": "secret"}},
  "sitemap": {"hosts": ["https://e2eetext.com"], "paths": ["/"]}
}`
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "sitemap.hosts") {
		t.Fatalf("Load() error = %v, want sitemap.hosts", err)
	}
}

func TestExampleConfigsMatchDefaultSitemap(t *testing.T) {
	paths := []string{
		filepath.Join("..", "..", "..", "server", "config.example.json"),
		filepath.Join("..", "..", "..", "maintenance", "ec2", "config", "config.example.json"),
	}
	want := DefaultSitemap()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var cfg fileConfig
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		got, err := normalizeSitemap(cfg.Sitemap)
		if err != nil {
			t.Fatalf("normalize %s: %v", path, err)
		}
		if !sameStrings(got.Hosts, want.Hosts) || !sameStrings(got.Paths, want.Paths) {
			t.Fatalf("%s sitemap = %+v, want %+v", path, got, want)
		}
	}
}

func loadTestConfig(t *testing.T, contents string) Config {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("DATABASE_URL", "postgres://messenger:messenger@localhost:5432/messenger?sslmode=disable")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return cfg
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestMetricsConfigEnabled(t *testing.T) {
	tests := []struct {
		name string
		cfg  MetricsConfig
		want bool
	}{
		{"both set", MetricsConfig{Region: "us-east-2", Namespace: "E2EEText/Messenger"}, true},
		{"no namespace", MetricsConfig{Region: "us-east-2"}, false},
		{"no region", MetricsConfig{Namespace: "E2EEText/Messenger"}, false},
		{"empty", MetricsConfig{}, false},
	}
	for _, tt := range tests {
		if got := tt.cfg.Enabled(); got != tt.want {
			t.Errorf("%s: Enabled() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func setWSServiceEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WS_ADDR", "")
	t.Setenv("EVENTS_TOPIC_ARN", "arn:aws:sns:us-east-2:123456789012:e2eetext-dev-events")
	t.Setenv("AWS_REGION", "us-east-2")
	t.Setenv("WS_QUEUE_PREFIX", "e2eetext-dev-ws-")
	t.Setenv("WS_API_URL", "http://api:8080")
	writeWSServiceConfig(t, `{}`)
}

// writeWSServiceConfig writes the JSON config the WS service reads and points
// CONFIG_PATH at it.
func writeWSServiceConfig(t *testing.T, contents string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	t.Setenv("CONFIG_PATH", path)
}

func TestLoadWSServiceDefaultsAddr(t *testing.T) {
	setWSServiceEnv(t)

	cfg, err := LoadWSService()
	if err != nil {
		t.Fatalf("LoadWSService() error = %v", err)
	}
	if cfg.Addr != ":8081" {
		t.Errorf("Addr = %q, want :8081", cfg.Addr)
	}
	if cfg.QueuePrefix != "e2eetext-dev-ws-" || cfg.Region != "us-east-2" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadWSServiceReadsAPIURL(t *testing.T) {
	setWSServiceEnv(t)
	t.Setenv("WS_API_URL", " https://api.internal:8443 ")

	cfg, err := LoadWSService()
	if err != nil {
		t.Fatalf("LoadWSService() error = %v", err)
	}
	if cfg.APIURL != "https://api.internal:8443" {
		t.Errorf("APIURL = %q", cfg.APIURL)
	}
}

func TestLoadWSServiceRequiresSettings(t *testing.T) {
	cases := []struct {
		env  string
		want string
	}{
		{"EVENTS_TOPIC_ARN", "EVENTS_TOPIC_ARN is required"},
		{"AWS_REGION", "AWS_REGION is required"},
		{"WS_QUEUE_PREFIX", "WS_QUEUE_PREFIX is required"},
		{"WS_API_URL", "WS_API_URL is required"},
	}
	for _, tc := range cases {
		t.Run(tc.env, func(t *testing.T) {
			setWSServiceEnv(t)
			t.Setenv(tc.env, "")
			_, err := LoadWSService()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}

	t.Run("api url scheme", func(t *testing.T) {
		setWSServiceEnv(t)
		t.Setenv("WS_API_URL", "api:8080")
		_, err := LoadWSService()
		if err == nil || !strings.Contains(err.Error(), "WS_API_URL must be an http(s) URL") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestLoadWSServiceRateLimit(t *testing.T) {
	setWSServiceEnv(t)
	cfg, err := LoadWSService()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimit != (RateLimitConfig{RequestsPerMinute: 30, Burst: 10}) {
		t.Errorf("default RateLimit = %+v", cfg.RateLimit)
	}

	writeWSServiceConfig(t, `{"rate_limits": {"ws": {"requests_per_minute": 20, "burst": 5}}}`)
	cfg, err = LoadWSService()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimit != (RateLimitConfig{RequestsPerMinute: 20, Burst: 5}) {
		t.Errorf("RateLimit = %+v", cfg.RateLimit)
	}

	writeWSServiceConfig(t, `{"rate_limits": {"ws": {"requests_per_minute": 0, "burst": 0}}}`)
	cfg, err = LoadWSService()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimit != (RateLimitConfig{}) {
		t.Errorf("disabled RateLimit = %+v", cfg.RateLimit)
	}
}

func TestLoadWSServiceRequiresConfigFile(t *testing.T) {
	setWSServiceEnv(t)
	t.Setenv("CONFIG_PATH", "")
	if _, err := LoadWSService(); err == nil || !strings.Contains(err.Error(), "CONFIG_PATH is required") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadEventPublisher(t *testing.T) {
	for _, name := range []string{"EVENTS_PUBLISH_QUEUE_SIZE", "EVENTS_PUBLISH_WORKERS", "EVENTS_PUBLISH_TIMEOUT", "EVENTS_PUBLISH_MAX_FRAME_BYTES"} {
		t.Setenv(name, "")
	}
	cfg, err := LoadEventPublisher()
	if err != nil {
		t.Fatal(err)
	}
	if cfg != DefaultEventPublisher() {
		t.Errorf("default cfg = %+v", cfg)
	}

	t.Setenv("EVENTS_PUBLISH_QUEUE_SIZE", "10")
	t.Setenv("EVENTS_PUBLISH_WORKERS", "2")
	t.Setenv("EVENTS_PUBLISH_TIMEOUT", "3s")
	t.Setenv("EVENTS_PUBLISH_MAX_FRAME_BYTES", "4096")
	cfg, err = LoadEventPublisher()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.QueueSize != 10 || cfg.Workers != 2 || cfg.Timeout != 3*time.Second || cfg.MaxFrameBytes != 4096 {
		t.Errorf("cfg = %+v", cfg)
	}

	for _, env := range []string{"EVENTS_PUBLISH_QUEUE_SIZE", "EVENTS_PUBLISH_WORKERS", "EVENTS_PUBLISH_TIMEOUT", "EVENTS_PUBLISH_MAX_FRAME_BYTES"} {
		t.Run(env, func(t *testing.T) {
			t.Setenv(env, "-1")
			if _, err := LoadEventPublisher(); err == nil || !strings.Contains(err.Error(), env) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
