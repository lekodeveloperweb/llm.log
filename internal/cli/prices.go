package cli

import (
	"fmt"
	"log"

	"github.com/lanesket/llm.log/internal/backfill"
	"github.com/lanesket/llm.log/internal/pricing"
	"github.com/lanesket/llm.log/internal/storage"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(updatePricesCmd)
}

var updatePricesCmd = &cobra.Command{
	Use:   "update-prices",
	Short: "Update pricing data from upstream",
	RunE: func(cmd *cobra.Command, args []string) error {
		dir := DataDir()

		db := pricing.NewDB(dir)
		if err := db.Update(); err != nil {
			return err
		}

		store, err := storage.Open(dir)
		if err != nil {
			return fmt.Errorf("open storage: %w", err)
		}
		defer store.Close()

		if n, err := backfill.Run(store, db); err != nil {
			log.Printf("warning: usage backfill failed: %v", err)
		} else if n > 0 {
			fmt.Printf("Recovered token usage for %d past requests.\n", n)
		}

		updated, err := db.BackfillCosts(store)
		if err != nil {
			log.Printf("warning: backfill failed: %v", err)
		} else if updated > 0 {
			fmt.Printf("Repriced %d past requests with new pricing data.\n", updated)
		} else {
			fmt.Println("No past requests needed repricing.")
		}

		fmt.Println("Pricing data updated.")
		return nil
	},
}
