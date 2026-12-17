// Package config loads runtime settings from environment variables.
package config

import (
	"os"
	"strconv"
)

type Config struct {
	Addr        string
	DatabaseURL string
	Workers     int
	// Optional: creates this admin on first boot instead of the setup screen.
	AdminEmail    string
	AdminPassword string
	FFmpeg        string
	Espeak        string

	// Seeds: used once, on first boot, to create provider rows. After that,
	// providers are managed from the UI (Providers page).
	OpenAIKey       string
	OpenAIBaseURL   string
	OpenAITTSModel  string
	OpenAIChatModel string
	ElevenLabsKey   string
	ElevenLabsModel string
	DeepgramKey     string
	GoogleKey       string
	AzureKey        string
	AzureRegion     string
	AnthropicKey    string
	AnthropicModel  string
}

func Load() Config {
	return Config{
		Addr:            env("ADDR", ":8080"),
		DatabaseURL:     env("DATABASE_URL", "postgres://recmgr:recmgr@localhost:5432/recmgr?sslmode=disable"),
		Workers:         envInt("WORKERS", 3),
		AdminEmail:      os.Getenv("ADMIN_EMAIL"),
		AdminPassword:   os.Getenv("ADMIN_PASSWORD"),
		FFmpeg:          env("FFMPEG_PATH", "ffmpeg"),
		Espeak:          env("ESPEAK_PATH", "espeak-ng"),
		OpenAIKey:       os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:   env("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		OpenAITTSModel:  env("OPENAI_TTS_MODEL", "gpt-4o-mini-tts"),
		OpenAIChatModel: env("OPENAI_CHAT_MODEL", "gpt-4.1-mini"),
		ElevenLabsKey:   os.Getenv("ELEVENLABS_API_KEY"),
		ElevenLabsModel: env("ELEVENLABS_MODEL", "eleven_multilingual_v2"),
		DeepgramKey:     os.Getenv("DEEPGRAM_API_KEY"),
		GoogleKey:       os.Getenv("GOOGLE_TTS_API_KEY"),
		AzureKey:        os.Getenv("AZURE_SPEECH_KEY"),
		AzureRegion:     env("AZURE_SPEECH_REGION", "eastus"),
		AnthropicKey:    os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicModel:  env("ANTHROPIC_MODEL", "claude-opus-5-5"),
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}
