package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Setting reads one store-wide setting; ok is false when it was never set.
func Setting(q Queryer, key string) (value string, ok bool, err error) {
	err = q.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SettingOr reads a setting, or returns def when it is unset or unreadable.
func SettingOr(q Queryer, key, def string) string {
	if v, ok, err := Setting(q, key); err == nil && ok {
		return v
	}
	return def
}

// SettingList reads a comma-separated setting as a list, dropping blanks.
func SettingList(q Queryer, key string) []string {
	var out []string
	for _, s := range strings.Split(SettingOr(q, key, ""), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// SetSetting writes a setting; an empty value removes it.
func SetSetting(tx *Tx, key, value string) error {
	tx.Touch("setting:" + key)
	if value == "" {
		_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, key)
		return err
	}
	_, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
