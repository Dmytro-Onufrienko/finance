// Package handlers contains HTTP handlers grouped by feature.
package handlers

import (
	"database/sql"
	"log/slog"

	"finance/internal/config"
)

type Handlers struct {
	Cfg *config.Config
	DB  *sql.DB
	Log *slog.Logger
}
