package config

import "github.com/ilyakaznacheev/cleanenv"

type Config struct {
	Host            string    `yaml:"host" env:"BACKEND_HOST" env-default:"127.0.0.1"`
	Port            string    `yaml:"port" env:"BACKEND_PORT" env-default:"3000"`
	Database        Database  `yaml:"database"`
	Inference       Inference `yaml:"inference"`
	S3              S3        `yaml:"s3"`
	FrontendOrigins string    `yaml:"frontend_origins" env:"FRONTEND_ORIGINS" env-default:"http://localhost:5173,http://localhost:4173,http://127.0.0.1:5173,http://127.0.0.1:4173"`
}

type Database struct {
	Port     string `yaml:"port" env:"DB_PORT" env-default:"5432"`
	Domain   string `yaml:"domain" env:"DB_HOST" env-default:"127.0.0.1"`
	User     string `yaml:"user" env:"DB_USER" env-default:"main"`
	Password string `yaml:"password" env:"DB_PASSWORD" env-default:"qwerty"`
	DBName   string `yaml:"dbname" env:"DB_NAME" env-default:"tts"`
}

type Inference struct {
	BaseURL string `yaml:"base_url" env:"INFERENCE_BASE_URL" env-default:"https://iamsoloma--example-tts-webapp-fastapi-app.us-east.modal.run"`
}

type S3 struct {
	Endpoint  string `yaml:"endpoint" env:"S3_ENDPOINT" env-default:"127.0.0.1:9000"`
	AccessKey string `yaml:"access_key" env:"S3_ACCESS_KEY" env-default:"tts-local-access"`
	SecretKey string `yaml:"secret_key" env:"S3_SECRET_KEY" env-default:"tts-local-secret-2026"`
	Bucket    string `yaml:"bucket" env:"S3_BUCKET" env-default:"tts-comparison"`
	Region    string `yaml:"region" env:"S3_REGION" env-default:"us-east-1"`
	UseSSL    bool   `yaml:"use_ssl" env:"S3_USE_SSL" env-default:"false"`
}

func MustLoadConf() Config {
	var config Config

	if err := cleanenv.ReadConfig("./config.yaml", &config); err != nil {
		panic(err)
	}
	if err := cleanenv.ReadEnv(&config); err != nil {
		panic(err)
	}
	return config
}
