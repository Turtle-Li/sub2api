package repository

import (
	"database/sql"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type channelMonitorV3Repository struct{ db *sql.DB }

func NewChannelMonitorV3Repository(db *sql.DB) service.ChannelMonitorV3Repository {
	return &channelMonitorV3Repository{db: db}
}
