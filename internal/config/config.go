package config

import (
	"fmt"
	"log"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type EnvConfig struct {
	DBUrl              string        `env:"DATABASE_URL"`
	Port               string        `env:"PORT"`
	JWTSecretKey       string        `env:"JWT_SECRET_KEY"`
	AccessTokenExpiry  time.Duration `env:"ACCESS_TOKEN_EXPIRY"`
	RefreshTokenExpiry time.Duration `env:"REFRESH_TOKEN_EXPIRY"`
	RefreshSecretKey   string        `env:"REFRESH_SECRET_KEY"`
	CORSAllowedOrigins []string      `env:"CORS_ALLOWED_ORIGINS"`
	CrossSiteCookies   bool          `env:"COOKIE_CROSS_SITE"` // true when the frontend is on another site than the API (needs HTTPS)
	GCSEnabled         bool          `env:"GCS_ENABLE"`        // PDF uploads work only when true
	GCSBucketName      string        `env:"GCS_BUCKET_NAME"`
	CDNDomain          string        `env:"CDN_DOMAIN"`      // Cloud CDN origin serving the bucket, e.g. https://cdn.example.com
	CDNKeyName         string        `env:"CDN_KEY_NAME"`    // signed URL key name on the CDN backend bucket
	CDNSigningKey      string        `env:"CDN_SIGNING_KEY"` // base64url signed URL key secret
	ResendAPIKey       string        `env:"RESEND_API_KEY"`
	EmailFrom          string        `env:"EMAIL_FROM"`         // sender address; the display name is set by the email package
	EmailRatePerSecond int           `env:"EMAIL_RATE_PER_SEC"` // cap on Resend API calls per second (Resend's default limit is 2)
	TrustProxy         bool          `env:"TRUST_PROXY"`        // read the client IP from X-Forwarded-For; only behind a proxy that sets it
	// The public website's /api/revalidate and its shared secret. Both empty = the website is not told about
	// batch and banner edits and picks them up within an hour.
	WebsiteRevalidateURL    string `env:"WEBSITE_REVALIDATE_URL"`
	WebsiteRevalidateSecret string `env:"WEBSITE_REVALIDATE_SECRET"`
}

func MustLoad() EnvConfig {
	var cfg EnvConfig
	// .env is optional; env vars may come from the environment (e.g. docker compose)
	err := godotenv.Load()
	if err != nil {
		log.Println("No .env file found, using environment variables")
	}
	cfg.DBUrl = os.Getenv("DATABASE_URL")
	cfg.Port = os.Getenv("PORT")
	cfg.JWTSecretKey = os.Getenv("JWT_SECRET_KEY")
	cfg.AccessTokenExpiry, err = time.ParseDuration(os.Getenv("ACCESS_TOKEN_EXPIRY"))
	if err != nil {
		log.Fatal("Error parsing ACCESS_TOKEN_EXPIRY")
	}
	days, err := strconv.Atoi(os.Getenv("REFRESH_TOKEN_EXPIRY"))
	if err != nil {
		// Handle error if the environment variable isn't a valid number
		days = 0
	}

	// Correctly multiply and cast to time.Duration
	cfg.RefreshTokenExpiry = time.Duration(days) * 24 * time.Hour
	if err != nil {
		log.Fatal("Error parsing REFRESH_TOKEN_EXPIRY")
	}
	cfg.RefreshSecretKey = os.Getenv("REFRESH_SECRET_KEY")
	// comma-separated list of browser origins allowed to call the API
	origins := os.Getenv("CORS_ALLOWED_ORIGINS")
	if origins == "" {
		origins = "http://localhost:3001"
	}
	cfg.CORSAllowedOrigins = strings.Split(origins, ",")
	cfg.CrossSiteCookies = strings.EqualFold(strings.TrimSpace(os.Getenv("COOKIE_CROSS_SITE")), "true")
	cfg.GCSEnabled = strings.EqualFold(strings.TrimSpace(os.Getenv("GCS_ENABLE")), "true")
	cfg.GCSBucketName = os.Getenv("GCS_BUCKET_NAME")
	if cfg.GCSBucketName == "" {
		cfg.GCSBucketName = "vipin-lms"
	}
	cfg.CDNDomain = os.Getenv("CDN_DOMAIN")
	cfg.CDNKeyName = os.Getenv("CDN_KEY_NAME")
	cfg.CDNSigningKey = os.Getenv("CDN_SIGNING_KEY")
	if cfg.GCSEnabled && cfg.CDNDomain == "" {
		log.Fatal("CDN_DOMAIN is not set but GCS_ENABLE is true")
	}
	if cfg.GCSEnabled && cfg.CDNKeyName == "" {
		log.Fatal("CDN_KEY_NAME is not set but GCS_ENABLE is true")
	}
	if cfg.GCSEnabled && cfg.CDNSigningKey == "" {
		log.Fatal("CDN_SIGNING_KEY is not set but GCS_ENABLE is true")
	}
	cfg.ResendAPIKey = strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if cfg.ResendAPIKey == "" {
		log.Fatal("RESEND_API_KEY is not set in the environment variables")
	}
	if !strings.HasPrefix(cfg.ResendAPIKey, "re_") {
		log.Fatal("RESEND_API_KEY is invalid: Resend keys start with re_")
	}
	from := strings.TrimSpace(os.Getenv("EMAIL_FROM"))
	if from == "" {
		log.Fatal("EMAIL_FROM is not set in the environment variables")
	}
	// EMAIL_FROM may be a bare address or "Name <address>"; only the address is kept.
	parsedFrom, err := mail.ParseAddress(from)
	if err != nil {
		log.Fatal("EMAIL_FROM is not a valid email address")
	}
	cfg.EmailFrom = parsedFrom.Address
	cfg.EmailRatePerSecond = 2
	if v := strings.TrimSpace(os.Getenv("EMAIL_RATE_PER_SEC")); v != "" {
		cfg.EmailRatePerSecond, err = strconv.Atoi(v)
		if err != nil || cfg.EmailRatePerSecond < 1 {
			log.Fatal("EMAIL_RATE_PER_SEC must be a positive integer")
		}
	}
	cfg.TrustProxy = strings.EqualFold(strings.TrimSpace(os.Getenv("TRUST_PROXY")), "true")
	cfg.WebsiteRevalidateURL = strings.TrimSpace(os.Getenv("WEBSITE_REVALIDATE_URL"))
	cfg.WebsiteRevalidateSecret = strings.TrimSpace(os.Getenv("WEBSITE_REVALIDATE_SECRET"))
	if cfg.WebsiteRevalidateURL != "" && !strings.HasPrefix(cfg.WebsiteRevalidateURL, "https://") && !strings.HasPrefix(cfg.WebsiteRevalidateURL, "http://localhost") {
		log.Fatal("WEBSITE_REVALIDATE_URL must be an https:// address")
	}
	if cfg.WebsiteRevalidateURL != "" && len(cfg.WebsiteRevalidateSecret) < 16 {
		log.Fatal("WEBSITE_REVALIDATE_SECRET must be at least 16 characters when WEBSITE_REVALIDATE_URL is set")
	}
	if cfg.DBUrl == "" {
		log.Fatal("DATABASE_URL is not set in the environment variables")
	}
	if cfg.Port == "" {
		log.Fatal("PORT is not set in the environment variables")
	}
	if cfg.JWTSecretKey == "" {
		log.Fatal("JWT_SECRET_KEY is not set in the environment variables")
	}
	if cfg.AccessTokenExpiry == 0 {
		log.Fatal("ACCESS_TOKEN_EXPIRY is not set in the environment variables")
	}
	fmt.Println("Configuration loaded successfully")
	return cfg
}
