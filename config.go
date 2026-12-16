package main

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Source    SourceConfig `yaml:"source"`
	Target    TargetConfig `yaml:"target"`
	Run       RunConfig    `yaml:"run"`
	StateFile string       `yaml:"state_file"`
}

type SourceConfig struct {
	Type          string `yaml:"type"` // csv | sql
	Path          string `yaml:"path"` // csv
	Delimiter     string `yaml:"delimiter"`
	Driver        string `yaml:"driver"` // pgx | mysql | sqlite
	DSN           string `yaml:"dsn"`
	Query         string `yaml:"query"`
	MarkPublished string `yaml:"mark_published"` // optionnel : UPDATE ... (id, remote_id)
	IDColumn      string `yaml:"id_column"`
	PublishAtCol  string `yaml:"publish_at_column"`
}

type TargetConfig struct {
	URL          string            `yaml:"url"`
	Method       string            `yaml:"method"`
	Headers      map[string]string `yaml:"headers"`
	Body         string            `yaml:"body"`
	SuccessCodes []int             `yaml:"success_codes"`
	IDField      string            `yaml:"id_field"` // champ JSON de la réponse contenant l'id distant
	Timeout      time.Duration     `yaml:"timeout"`
	MaxRetries   int               `yaml:"max_retries"`
}

type RunConfig struct {
	Limit  int           `yaml:"limit"`
	Delay  time.Duration `yaml:"delay"`
	DryRun bool          `yaml:"dry_run"`
}

func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// ${VAR} -> variable d'environnement (secrets hors du fichier)
	expanded := os.ExpandEnv(string(raw))
	var c Config
	if err := yaml.Unmarshal([]byte(expanded), &c); err != nil {
		return nil, fmt.Errorf("config invalide: %w", err)
	}
	c.defaults()
	return &c, c.validate()
}

func (c *Config) defaults() {
	if c.Source.IDColumn == "" {
		c.Source.IDColumn = "id"
	}
	if c.Source.Delimiter == "" {
		c.Source.Delimiter = ","
	}
	if c.Target.Method == "" {
		c.Target.Method = "POST"
	}
	if len(c.Target.SuccessCodes) == 0 {
		c.Target.SuccessCodes = []int{200, 201, 202}
	}
	if c.Target.Timeout == 0 {
		c.Target.Timeout = 30 * time.Second
	}
	if c.Target.MaxRetries == 0 {
		c.Target.MaxRetries = 3
	}
	if c.StateFile == "" {
		c.StateFile = "published.json"
	}
}

func (c *Config) validate() error {
	switch c.Source.Type {
	case "csv":
		if c.Source.Path == "" {
			return fmt.Errorf("source.path requis pour csv")
		}
	case "sql":
		if c.Source.Driver == "" || c.Source.DSN == "" || c.Source.Query == "" {
			return fmt.Errorf("source.driver, source.dsn et source.query requis pour sql")
		}
	default:
		return fmt.Errorf("source.type doit être csv ou sql (reçu %q)", c.Source.Type)
	}
	if c.Target.URL == "" || c.Target.Body == "" {
		return fmt.Errorf("target.url et target.body requis")
	}
	return nil
}
