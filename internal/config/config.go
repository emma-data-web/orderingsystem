package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)


type Config struct {
	Port                string
	DatabaseURL         string
	DBMaxConns          int32
	DBMinConns          int32
	StripeSecretKey     string
	StripeWebhookSecret string
	StripeCurrency      string
	BrevoSMTPHost       string
	BrevoSMTPPort       string
	BrevoSMTPUser       string
	BrevoSMTPPass       string
	BrevoSenderEmail    string
	BrevoSenderName     string
	OwnerEmail          string
	Environment         string
}


func Load() *Config {
	loadDotEnv(".env")

	return &Config{
		Port:                getEnv("PORT", "8080"),
		DatabaseURL:         getEnv("DATABASE_URL", getEnv("DB_URL", "postgres://postgres:password123@localhost:5432/book_ticket_db?sslmode=disable")),
		DBMaxConns:          getEnvInt32("DB_MAX_CONNS", 25),
		DBMinConns:          getEnvInt32("DB_MIN_CONNS", 5),
		StripeSecretKey:     getEnv("STRIPE_SECRET_KEY", ""),
		StripeWebhookSecret: getEnv("STRIPE_WEBHOOK_SECRET", ""),
		StripeCurrency:      strings.ToLower(getEnv("STRIPE_CURRENCY", "usd")),
		BrevoSMTPHost:       getEnv("BREVO_SMTP_HOST", "smtp-relay.brevo.com"),
		BrevoSMTPPort:       getEnv("BREVO_SMTP_PORT", "587"),
		BrevoSMTPUser:       getEnv("BREVO_SMTP_USER", ""),
		BrevoSMTPPass:       getEnv("BREVO_SMTP_PASS", ""),
		BrevoSenderEmail:    getEnv("BREVO_SENDER_EMAIL", ""),
		BrevoSenderName:     getEnv("BREVO_SENDER_NAME", "Book Store"),
		OwnerEmail:          getEnv("OWNER_EMAIL", ""),
		Environment:         getEnv("ENVIRONMENT", "development"),
	}
}

// loadDotEnv loads simple KEY=VALUE pairs from a local file without external deps.
// Existing process environment variables always take precedence.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}

func getEnv(key, defaultVal string) string {
	if val, exists := os.LookupEnv(key); exists && val != "" {
		return val
	}
	return defaultVal
}

func getEnvInt32(key string, defaultVal int32) int32 {
	valStr := getEnv(key, "")
	if valStr == "" {
		return defaultVal
	}
	parsed, err := strconv.ParseInt(valStr, 10, 32)
	if err != nil {
		return defaultVal
	}
	return int32(parsed)
}
