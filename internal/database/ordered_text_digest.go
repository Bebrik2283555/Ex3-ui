package database

import (
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"strconv"

	modernsqlite "modernc.org/sqlite"
)

func init() {
	modernsqlite.MustRegisterFunction("xui_ordered_text_digest", &modernsqlite.FunctionImpl{
		NArgs:         1,
		Deterministic: true,
		MakeAggregate: func(modernsqlite.FunctionContext) (modernsqlite.AggregateFunction, error) {
			return &sqliteOrderedDigest{NewOrderedTextDigest()}, nil
		},
	})
}

type sqliteOrderedDigest struct{ digest *OrderedTextDigest }

func (d *sqliteOrderedDigest) Step(_ *modernsqlite.FunctionContext, args []driver.Value) error {
	value, ok := args[0].(string)
	if !ok {
		return fmt.Errorf("ordered digest requires text, got %T", args[0])
	}
	d.digest.Step(value)
	return nil
}

func (d *sqliteOrderedDigest) WindowInverse(_ *modernsqlite.FunctionContext, _ []driver.Value) error {
	return errors.New("ordered digest cannot remove values from its window")
}

func (d *sqliteOrderedDigest) WindowValue(_ *modernsqlite.FunctionContext) (driver.Value, error) {
	return d.digest.Done(), nil
}
func (d *sqliteOrderedDigest) Final(_ *modernsqlite.FunctionContext) {}

// OrderedTextDigest hashes a sequence with byte lengths framing each value.
type OrderedTextDigest struct {
	sum hash.Hash
}

func NewOrderedTextDigest() *OrderedTextDigest {
	return &OrderedTextDigest{sum: sha256.New()}
}

func (d *OrderedTextDigest) Step(value string) {
	var buf [21]byte
	header := append(strconv.AppendInt(buf[:0], int64(len(value)), 10), ':')
	_, _ = d.sum.Write(header)
	_, _ = io.WriteString(d.sum, value)
}

func (d *OrderedTextDigest) Done() string {
	return hex.EncodeToString(d.sum.Sum(nil))
}
