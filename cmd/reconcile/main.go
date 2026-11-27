// Command reconcile checks the ledger invariants against a database and prints a report.
//
//	DATABASE_URL=postgres://... reconcile
//
// Exit status: 0 = ledger consistent, 1 = violations found, 2 = could not run.
// It only reads, so it is safe against a live database.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/alekseibaryshnikov/money-money/internal/reconcile"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
)

func main() { os.Exit(run()) }

func run() int {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db, err := postgres.Open(ctx, url)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer db.Close()

	rep, err := reconcile.Run(ctx, db.Pool)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	fmt.Print(rep.String())
	if !rep.OK() {
		return 1
	}
	return 0
}
