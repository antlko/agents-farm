package state

import "strings"

// The service images this worker pulled itself (protocol revision 13). A ref is
// recorded when the worker pulled it because it was not on the machine, never for one
// that was already there, so the disk card and `farm-node clean` only offer what the
// farm brought. One kv row per image keeps two steps from overwriting each other.
const prefixPulled = "pulled_image:"

// AddPulledImage records an image the worker pulled.
func (d *DB) AddPulledImage(ref string) error {
	if ref == "" {
		return nil
	}
	_, err := d.db.Exec(`INSERT INTO kv(key,value) VALUES(?,'1') ON CONFLICT(key) DO NOTHING`, prefixPulled+ref)
	return err
}

// DropPulledImage forgets an image (it is gone from Docker).
func (d *DB) DropPulledImage(ref string) error { return d.Delete(prefixPulled + ref) }

// PulledImages lists the recorded images, sorted.
func (d *DB) PulledImages() ([]string, error) {
	rows, err := d.db.Query(`SELECT key FROM kv WHERE substr(key,1,?)=? ORDER BY key`, len(prefixPulled), prefixPulled)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, strings.TrimPrefix(k, prefixPulled))
	}
	return out, rows.Err()
}
