package config

import "testing"

var envKeys = []string{"PORT", "ENV", "DATABASE_URL", "JWT_SECRET", "JWT_ISSUER", "JWT_AUDIENCE", "SERVICE_API_KEY", "LOG_LEVEL",
	"UPLOADS_DIR", "S3_ENDPOINT", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY", "S3_USE_SSL", "S3_PUBLIC_URL"}

func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range envKeys {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func required() map[string]string {
	return map[string]string{"DATABASE_URL": "postgres://x", "JWT_SECRET": "s", "SERVICE_API_KEY": "k"}
}

func with(base map[string]string, extra map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func TestLoadAppliesDefaults(t *testing.T) {
	setEnv(t, required())
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8087" || cfg.Env != "development" || cfg.JWTIssuer != "goodfood-auth" || cfg.JWTAudience != "goodfood-api" ||
		cfg.UploadsDir != "/data/uploads" || cfg.S3.Bucket != "" || !cfg.S3.UseSSL {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestLoadRefusesToStartWithoutASecret(t *testing.T) {
	for _, missing := range []string{"DATABASE_URL", "JWT_SECRET", "SERVICE_API_KEY"} {
		t.Run(missing, func(t *testing.T) {
			env := required()
			delete(env, missing)
			setEnv(t, env)
			if _, err := Load(); err == nil {
				t.Fatalf("Load succeeded without %s", missing)
			}
		})
	}
}

func TestLoadObjectStorage(t *testing.T) {
	s3 := map[string]string{"S3_BUCKET": "avatars", "S3_ENDPOINT": "s3.example.com", "S3_PUBLIC_URL": "https://cdn.example.com", "S3_USE_SSL": "false"}

	setEnv(t, with(required(), s3))
	cfg, err := Load()
	if err != nil || cfg.S3.Bucket != "avatars" || cfg.S3.UseSSL {
		t.Errorf("complete S3 config = %+v, %v", cfg, err)
	}

	for _, missing := range []string{"S3_ENDPOINT", "S3_PUBLIC_URL"} {
		env := with(required(), s3)
		delete(env, missing)
		setEnv(t, env)
		if _, err := Load(); err == nil {
			t.Errorf("a bucket without %s must be refused", missing)
		}
	}
}

// Avatars on a pod disk are lost at the next restart and not shared between replicas.
func TestProductionRequiresObjectStorage(t *testing.T) {
	setEnv(t, with(required(), map[string]string{"ENV": "production"}))
	if _, err := Load(); err == nil {
		t.Error("production without a bucket must be refused")
	}
	setEnv(t, with(required(), map[string]string{"ENV": "production", "S3_BUCKET": "b", "S3_ENDPOINT": "e", "S3_PUBLIC_URL": "u"}))
	if _, err := Load(); err != nil {
		t.Errorf("production with a bucket: %v", err)
	}
}
