package catalog

import (
	"context"
	"encoding/json"

	"github.com/nianzhibai/91/backend/internal/persistence"
)

func (c *Catalog) LoadOnlineDetailJobs(ctx context.Context) ([]json.RawMessage, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT record FROM online_detail_jobs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []json.RawMessage
	for rows.Next() {
		var record []byte
		if err := rows.Scan(&record); err != nil {
			return nil, err
		}
		records = append(records, json.RawMessage(record))
	}
	return records, rows.Err()
}

func (c *Catalog) SaveOnlineDetailJob(ctx context.Context, id string, owner int64, state string, record []byte) error {
	return persistence.WithMutation(func() error {
		_, err := c.db.ExecContext(ctx, `INSERT INTO online_detail_jobs(id,owner_id,state,record) VALUES(?,?,?,?)
ON CONFLICT(id) DO UPDATE SET state=excluded.state, record=excluded.record`, id, owner, state, record)
		return err
	})
}

func (c *Catalog) DeleteOnlineDetailJob(ctx context.Context, id string) error {
	return persistence.WithMutation(func() error {
		_, err := c.db.ExecContext(ctx, `DELETE FROM online_detail_jobs WHERE id=?`, id)
		return err
	})
}
