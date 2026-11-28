package models

import (
	"encoding/json"

	"go-admin/common/models"
)

// BoardCache is the platform board's cached data package (首页数据看板).
// One row, id fixed at 1: the worker's board round rewrites the whole
// package every sync, and the read API serves exactly this row — readers
// never touch the pools, however many pages poll at once. GeneratedAt is
// both the freshness stamp and the version the front end polls with.
type BoardCache struct {
	models.Model
	GeneratedAt int64           // Unix seconds of the round that wrote it
	Payload     json.RawMessage `gorm:"type:json"` // service/board.Package as JSON
	models.ModelTime
}

func (*BoardCache) TableName() string    { return "nasub_board_cache" }
func (e *BoardCache) GetId() interface{} { return e.Id }
