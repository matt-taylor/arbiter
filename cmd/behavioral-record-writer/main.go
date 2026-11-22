package main

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/rs/zerolog"

	"github.com/domostack/arbiter/internal/behavioralrecord"
)

func main() {
	once := flag.Bool("once", false, "backfill [from, to) in 7-day chunks and exit")
	fromFlag := flag.String("from", "", "backfill start, RFC3339")
	toFlag := flag.String("to", "", "backfill end, RFC3339")
	flag.Parse()

	logger := zerolog.New(os.Stdout).With().Timestamp().Logger()
	cfg, err := behavioralrecord.LoadConfig()
	if err != nil {
		logger.Fatal().Err(err).Msg("writer config")
	}
	if !cfg.Enabled {
		logger.Info().Msg("behavioral record writer is disabled (BP_WRITER_ENABLED != true); exiting")
		return
	}

	db, err := sql.Open("mysql", cfg.DBDSN)
	if err != nil {
		logger.Fatal().Err(err).Msg("open mariadb")
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		logger.Fatal().Err(err).Msg("cannot reach mariadb")
	}
	if err := runMigrations(cfg.DBDSN, logger); err != nil {
		logger.Fatal().Err(err).Msg("migrations failed")
	}

	store := behavioralrecord.NewStore(db)
	runner := behavioralrecord.Runner{
		Loki:  behavioralrecord.Loki{Base: cfg.LokiURL},
		Store: store,
		Log:   logger,
	}

	if *once {
		from, to, err := parseRange(*fromFlag, *toFlag)
		if err != nil {
			logger.Fatal().Err(err).Msg("backfill range")
		}
		if err := runner.Backfill(ctx, from, to); err != nil {
			logger.Fatal().Err(err).Msg("backfill failed")
		}
		logger.Info().Time("from", from).Time("to", to).Msg("backfill finished")
		return
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		cancel()
	}()
	logger.Info().Str("loki", cfg.LokiURL).Dur("poll", cfg.Poll).Msg("behavioral record writer running")
	if err := runner.Daemon(ctx, cfg.Poll); err != nil && err != context.Canceled {
		logger.Fatal().Err(err).Msg("writer stopped")
	}
}

func parseRange(fromFlag, toFlag string) (time.Time, time.Time, error) {
	from, err := time.Parse(time.RFC3339, fromFlag)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to, err := time.Parse(time.RFC3339, toFlag)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return from.UTC(), to.UTC(), nil
}
