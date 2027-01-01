package database

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gombit-dev/gombit/contract"
	"github.com/gombit-dev/gombit/internal/wideint"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FilterKind is the column type an exact-match filter coerces its raw query
// string to before comparing. Filters arrive as strings (Huma does not support
// optional/pointer query params, so an empty string is the "absent" signal —
// the same convention the admin data plane uses), and the kind decides how the
// string is parsed and bound.
type FilterKind int

const (
	FilterString FilterKind = iota
	FilterInt
	FilterInt64
	FilterUint
	FilterBool
	FilterUUID
)

// This file holds the reusable list-query primitives (exact-match filter,
// text search, validated sort) that the generated resource list handler calls.
// The generator only emits calls for fields a resource declares filterable /
// searchable / sortable, so the query surface stays a safe, declared subset —
// the same contract the admin data plane applies (admin/resources.go), extracted
// here so both the framework-owned admin and generated apps share one behavior.

// FilterEq adds an exact-match `column = <raw coerced to kind>` predicate.
//
// For non-string kinds, an empty (or whitespace-only) raw value is a no-op — the
// filter was not supplied — so callers can chain one FilterEq per declared
// filterable field.
//
// For FilterString, an empty raw value ("") is a no-op, while leading,
// trailing, or whitespace-only values are bound as sent without trimming
// (issue #694); equality itself is up to the column's collation (MySQL's
// default ignores case and accents).
//
// A number that the column has no room for, such as 40000 for an int16, matches
// no row (issue #707). On PostgreSQL that takes a q with a Model.
//
// A raw value that does not parse as kind, or a string one no text column can
// hold (a NUL byte, invalid UTF-8: TextProblem), returns a D10 validation error
// (422) keyed on column. The column name is generator-controlled (a declared
// field's DB column); only raw is user input.
func FilterEq(ctx context.Context, q *gorm.DB, column string, kind FilterKind, raw string) (*gorm.DB, error) {
	return FilterEqNamed(ctx, q, column, column, kind, raw)
}

// FilterEqNamed is FilterEq for a field whose name in the API is not its
// column's, as with gorm:"column:..." (issue #732). The error is keyed on name,
// the parameter the client sent.
func FilterEqNamed(ctx context.Context, q *gorm.DB, name, column string, kind FilterKind, raw string) (*gorm.DB, error) {
	if kind != FilterString {
		raw = strings.TrimSpace(raw)
	}
	if raw == "" {
		return q, nil
	}
	var (
		value any
		err   error
	)
	switch kind {
	case FilterInt:
		value, err = strconv.Atoi(raw)
	case FilterInt64:
		value, err = strconv.ParseInt(raw, 10, 64)
	case FilterUint:
		// A uint column is a signed bigint on PostgreSQL, so a value over
		// MaxInt64 cannot be bound there (a 500); no row holds one anywhere.
		var u uint64
		u, err = strconv.ParseUint(raw, 10, 64)
		if err == nil && u > math.MaxInt64 {
			err = errInvalidFilter
		}
		value = uint(u)
	case FilterBool:
		value, err = strconv.ParseBool(raw)
	case FilterUUID:
		var id uuid.UUID
		id, err = uuid.Parse(raw)
		if err == nil {
			value = id.String()
		}
	default: // FilterString
		if TextProblem(raw) != "" {
			err = errInvalidFilter
		}
		value = raw
	}
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Validation(
			"The request contains invalid fields.",
			map[string][]string{name: {"invalid filter value"}},
		))
	}
	return q.Where(clause.Eq{Column: clause.Column{Name: column}, Value: wideint.Arg(q, q.Statement.Model, column, value)}), nil
}

var errInvalidFilter = errors.New("invalid filter value")

// Search adds a case-insensitive OR of `LOWER(col) LIKE LOWER(%term%)` across
// the given columns. An empty (or whitespace-only) term, or an empty column
// list, is a no-op. The term is treated as a literal: LIKE wildcards in it are
// escaped, so a user searching for "50%" matches the literal text, not a
// prefix. A term no text column can hold (a NUL byte, invalid UTF-8:
// TextProblem), which PostgreSQL refuses to compare, is a D10 validation error
// (422) on "search" (issue #444). Columns are generator-controlled; only the
// term is user input.
func Search(ctx context.Context, q *gorm.DB, columns []string, term string) (*gorm.DB, error) {
	term = strings.TrimSpace(term)
	if term == "" || len(columns) == 0 {
		return q, nil
	}
	if msg := TextProblem(term); msg != "" {
		return nil, contract.WithContext(ctx, contract.Validation(
			"The request contains invalid fields.",
			map[string][]string{"search": {msg}},
		))
	}
	pattern := "%" + escapeLike(term) + "%"
	ors := make([]clause.Expression, 0, len(columns))
	for _, col := range columns {
		ors = append(ors, clause.Expr{
			SQL:  "LOWER(" + quoteIdent(q, col) + ") LIKE LOWER(?) ESCAPE ?",
			Vars: []any{pattern, `\`},
		})
	}
	return q.Where(clause.Or(ors...)), nil
}

// ParseOrdering splits a Django-style `?ordering=` token into its field name and
// direction: a leading '-' means descending, e.g. "-created_at" → ("created_at",
// true). The admin data plane and generated list handlers share this spelling so
// the two contracts cannot drift.
func ParseOrdering(ordering string) (field string, desc bool) {
	field = strings.TrimSpace(ordering)
	if strings.HasPrefix(field, "-") {
		return strings.TrimSpace(strings.TrimPrefix(field, "-")), true
	}
	return field, false
}

// Ordering applies `ORDER BY` for a Django-style `?ordering=` value (optional
// leading '-' for DESC), validated against the allowed columns:
//
//   - empty ordering: order by fallback (the stable default, e.g. "id") when
//     fallback is non-empty; otherwise no ORDER BY is added.
//   - ordering field not in allowed: a 422 validation error on "ordering".
//   - any other field: order by it, then by fallback in the same direction as
//     the tiebreaker (`views DESC, id DESC`), so rows with equal sort keys keep
//     one order across LIMIT/OFFSET pages instead of repeating or vanishing
//     between them (issue #455). One direction lets a single index on
//     (field, fallback), which an InnoDB secondary index on field already is,
//     serve both field and -field.
//
// allowed and fallback are generator-controlled (a resource's declared sortable
// columns and its primary-key column); ordering is user input, matched by exact
// string equality so only a declared column can reach the query. fallback must
// be a unique column: a non-unique one leaves ties, and so pages, unordered.
func Ordering(ctx context.Context, q *gorm.DB, ordering string, allowed []string, fallback string) (*gorm.DB, error) {
	return order(ctx, q, ordering, func(field string) (string, bool) {
		return field, slices.Contains(allowed, field)
	}, fallback)
}

// OrderingNamed is Ordering for a resource with a sortable field whose name in
// the API is not its column's (issue #732). allowed is the column of each name
// that ?ordering= takes; fallback is a column, as in Ordering.
func OrderingNamed(ctx context.Context, q *gorm.DB, ordering string, allowed map[string]string, fallback string) (*gorm.DB, error) {
	return order(ctx, q, ordering, func(field string) (string, bool) {
		column, ok := allowed[field]
		return column, ok
	}, fallback)
}

func order(ctx context.Context, q *gorm.DB, ordering string, columnOf func(field string) (string, bool), fallback string) (*gorm.DB, error) {
	field, desc := ParseOrdering(ordering)
	if field == "" {
		if fallback != "" {
			q = q.Order(clause.OrderByColumn{Column: clause.Column{Name: fallback}})
		}
		return q, nil
	}
	column, permitted := columnOf(field)
	if !permitted {
		return nil, contract.WithContext(ctx, contract.Validation(
			"The request contains invalid fields.",
			map[string][]string{"ordering": {"ordering is not allowed for this field"}},
		))
	}
	q = q.Order(clause.OrderByColumn{Column: clause.Column{Name: column}, Desc: desc})
	if fallback != "" && fallback != column {
		q = q.Order(clause.OrderByColumn{Column: clause.Column{Name: fallback}, Desc: desc})
	}
	return q, nil
}

// escapeLike escapes the LIKE metacharacters so a search term matches literally
// under the `ESCAPE '\'` clause Search emits.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// quoteIdent quotes a column identifier using the active dialect's quoting rules.
func quoteIdent(db *gorm.DB, name string) string {
	var b strings.Builder
	db.QuoteTo(&b, name)
	return b.String()
}
