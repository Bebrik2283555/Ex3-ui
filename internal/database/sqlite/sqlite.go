// Package sqlite exposes the GORM SQLite dialect with the pure-Go driver.
package sqlite

import (
	"errors"
	"net/url"
	"strings"

	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
	modernsqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type Dialector struct {
	gormsqlite.Dialector
}

func Open(dsn string) gorm.Dialector {
	return Dialector{gormsqlite.Dialector{DriverName: "sqlite", DSN: normalizeDSN(dsn)}}
}

// normalizeDSN converts supported legacy driver options into per-connection pragmas.
func normalizeDSN(dsn string) string {
	path, tail, found := strings.Cut(dsn, "?")
	if !found {
		return dsn
	}
	params, err := url.ParseQuery(tail)
	if err != nil {
		return dsn
	}
	// A replacement connection can open while a cancelled transaction is
	// rolling back. Install the busy handler before journal_mode takes a lock.
	for _, pragma := range []string{"busy_timeout", "journal_mode", "synchronous", "foreign_keys"} {
		legacy := "_" + pragma
		if v := params.Get(legacy); v != "" {
			params.Add("_pragma", pragma+"("+v+")")
			params.Del(legacy)
		}
	}
	return path + "?" + params.Encode()
}

func (d Dialector) Translate(err error) error {
	var sqliteErr *modernsqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() {
		case sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY, sqlite3.SQLITE_CONSTRAINT_UNIQUE:
			return gorm.ErrDuplicatedKey
		case sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY:
			return gorm.ErrForeignKeyViolated
		}
	}
	return err
}
