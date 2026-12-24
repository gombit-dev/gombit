// Package types is an app's own types package: its name takes the import alias
// of gombit's, and its Date is not gombit's Date.
package types

import (
	"database/sql/driver"

	"github.com/google/uuid"
)

type Kind string

type Date string

// UUID is the UUID of another library.
type UUID [16]byte

func (u UUID) MarshalText() ([]byte, error) { return []byte(uuid.UUID(u).String()), nil }

func (u *UUID) UnmarshalText(text []byte) error { return (*uuid.UUID)(u).UnmarshalText(text) }

func (u UUID) Value() (driver.Value, error) { return uuid.UUID(u).Value() }

func (u *UUID) Scan(src any) error { return (*uuid.UUID)(u).Scan(src) }
