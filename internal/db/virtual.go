package db

import "database/sql"

// Virtual players (package virtual) are kept here as JSON, which that
// package reads and writes: their definitions - name, members - and the
// state of each one's Walze. Every player keeps every virtual player it
// has heard of, so any of them can show, steer and join it.

// VirtualRow is a virtual player's definition. Ver counts its changes; the
// higher wins, and on a tie the larger By (the instance that wrote it).
// A deleted one is kept, so a player that missed the deletion does not
// bring it back.
type VirtualRow struct {
	ID      string
	Ver     int64
	By      string
	Deleted bool
	Def     string
}

// Virtuals lists every definition kept.
func (d *DB) Virtuals() ([]VirtualRow, error) {
	rows, err := d.sql.Query(`SELECT id, ver, by, deleted, def FROM virtuals ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VirtualRow
	for rows.Next() {
		var v VirtualRow
		if err := rows.Scan(&v.ID, &v.Ver, &v.By, &v.Deleted, &v.Def); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// PutVirtual keeps a definition, in place of the one with its id.
func (d *DB) PutVirtual(v VirtualRow) error {
	_, err := d.sql.Exec(`INSERT INTO virtuals (id, ver, by, deleted, def) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET ver = excluded.ver, by = excluded.by, deleted = excluded.deleted, def = excluded.def`,
		v.ID, v.Ver, v.By, v.Deleted, v.Def)
	return err
}

// VirtualState is the state kept for a virtual player, "" for none.
func (d *DB) VirtualState(id string) string {
	var s string
	if err := d.sql.QueryRow(`SELECT state FROM virtual_state WHERE id = ?`, id).Scan(&s); err != nil && err != sql.ErrNoRows {
		return ""
	}
	return s
}

// SetVirtualState keeps a virtual player's state.
func (d *DB) SetVirtualState(id, state string) error {
	_, err := d.sql.Exec(`INSERT INTO virtual_state (id, state) VALUES (?, ?)
		ON CONFLICT(id) DO UPDATE SET state = excluded.state`, id, state)
	return err
}
