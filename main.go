package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "vinted" {
		log.SetFlags(0)
		vintedMain(os.Args[2:])
		return
	}
	cfgPath := flag.String("config", "config.yaml", "fichier de configuration")
	dryRun := flag.Bool("dry-run", false, "affiche les requêtes sans rien envoyer")
	limit := flag.Int("limit", -1, "nombre max d'articles à publier (écrase run.limit)")
	flag.Parse()

	log.SetFlags(log.Ltime)
	cfg, err := LoadConfig(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	if *dryRun {
		cfg.Run.DryRun = true
	}
	if *limit >= 0 {
		cfg.Run.Limit = *limit
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, cfg); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, cfg *Config) error {
	src, err := NewSource(cfg.Source)
	if err != nil {
		return err
	}
	defer src.Close()

	pub, err := NewPublisher(cfg.Target)
	if err != nil {
		return err
	}
	state, err := LoadState(cfg.StateFile)
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}

	articles, err := src.Fetch(ctx)
	if err != nil {
		return err
	}

	var ok, skipped, failed int
	for _, a := range articles {
		if ctx.Err() != nil {
			break
		}
		if cfg.Run.Limit > 0 && ok >= cfg.Run.Limit {
			break
		}
		id := a[cfg.Source.IDColumn]
		if id == "" {
			log.Printf("ligne ignorée : colonne %q vide", cfg.Source.IDColumn)
			skipped++
			continue
		}
		if state.Has(id) {
			skipped++
			continue
		}
		if !isDue(a[cfg.Source.PublishAtCol]) {
			skipped++
			continue
		}

		if cfg.Run.DryRun {
			url, body, err := pub.Render(a)
			if err != nil {
				log.Printf("[%s] template KO: %v", id, err)
				failed++
				continue
			}
			fmt.Printf("--- [dry-run] %s %s\n%s\n", cfg.Target.Method, url, body)
			ok++
			continue
		}

		remoteID, err := pub.Publish(ctx, a)
		if err != nil {
			log.Printf("[%s] ÉCHEC: %v", id, err)
			failed++
			continue
		}
		if err := state.Add(id, remoteID); err != nil {
			return fmt.Errorf("sauvegarde state: %w", err)
		}
		if err := src.MarkPublished(ctx, id, remoteID); err != nil {
			log.Printf("[%s] publié mais mark_published KO: %v", id, err)
		}
		log.Printf("[%s] publié ✓ %s", id, remoteID)
		ok++

		if cfg.Run.Delay > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(cfg.Run.Delay):
			}
		}
	}

	log.Printf("terminé : %d publiés, %d ignorés, %d échecs", ok, skipped, failed)
	if failed > 0 {
		os.Exit(1)
	}
	return nil
}

// isDue : vide => publiable maintenant ; sinon date <= maintenant.
func isDue(v string) bool {
	if v == "" {
		return true
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, time.Local); err == nil {
			return !t.After(time.Now())
		}
	}
	log.Printf("date publish_at illisible %q : article ignoré", v)
	return false
}
