package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/contract"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/field"
	"github.com/gombit-dev/gombit/internal/wideint"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type listInput struct {
	Slug     string `path:"slug" doc:"Registered model slug"`
	Page     int    `query:"page" doc:"1-based page"`
	PerPage  int    `query:"per_page" doc:"Page size"`
	Search   string `query:"search" doc:"Search term applied to Options.Search"`
	Ordering string `query:"ordering" doc:"Field from Options.Ordering; prefix with - for DESC"`
}

type writeInput struct {
	Slug string         `path:"slug" doc:"Registered model slug"`
	Body map[string]any `doc:"Writable field values keyed by registered field names"`
}

type itemInput struct {
	Slug string `path:"slug" doc:"Registered model slug"`
	ID   string `path:"id" doc:"Primary key value"`
}

type patchInput struct {
	Slug string         `path:"slug" doc:"Registered model slug"`
	ID   string         `path:"id" doc:"Primary key value"`
	Body map[string]any `doc:"Writable field values keyed by registered field names"`
}

// row is a registered model's field values keyed by field name. It exists
// so the admin data plane's generic responses have a named type: an
// anonymous map[string]any as a generic type parameter has no
// reflect.Type.Name(), so Huma's DefaultSchemaNamer falls back to Go's
// unnamed-type string ("map[string]interface {}") and that literal space
// and braces survive into the OpenAPI component name — producing e.g.
// "DataMetaListMapStringInterface {}PageMeta", which fails OpenAPI 3.1
// validation (component names must match ^[a-zA-Z0-9._-]+$).
type row map[string]any

type rowOutput struct {
	Body contract.Data[row]
}

type listOutput struct {
	Body contract.DataMeta[[]row, contract.PageMeta]
}

type deleteResult struct {
	OK bool `json:"ok" example:"true"`
}

type deleteOutput struct {
	Body contract.Data[deleteResult]
}

func (h *handlers) listResources(ctx context.Context, input *listInput) (*listOutput, error) {
	m, err := h.modelForAction(
		ctx,
		input.Slug,
		func(a Actions) bool { return a.List },
		func(p Permissions) string { return p.View },
	)
	if err != nil {
		return nil, err
	}
	db, err := h.db()
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("admin database is not attached"))
	}

	page, perPage := contract.ClampPage(input.Page, input.PerPage)

	q := db.WithContext(ctx).Model(m.newInstance())
	q, err = applySearch(ctx, q, m, input.Search)
	if err != nil {
		return nil, err
	}
	q, err = applyFilters(ctx, q, m, queryValues(ctx))
	if err != nil {
		return nil, err
	}

	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("count resources"))
	}

	q, err = applyOrdering(q, m, input.Ordering)
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Validation("The request contains invalid fields.", map[string][]string{
			"ordering": {err.Error()},
		}))
	}

	slice := m.newSlice()
	if err := withM2MPreloads(q, m).Offset(contract.PageOffset(page, perPage)).Limit(perPage).Find(slice).Error; err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("list resources"))
	}

	rows := make([]row, 0)
	m.forEach(slice, func(item any) {
		rows = append(rows, m.toRow(item))
	})
	if err := h.resolveRows(ctx, m, rows); err != nil {
		return nil, err
	}
	return &listOutput{
		Body: contract.DataMeta[[]row, contract.PageMeta]{
			Data: rows,
			Meta: &contract.PageMeta{Page: page, PerPage: perPage, Total: total},
		},
	}, nil
}

func (h *handlers) createResource(ctx context.Context, input *writeInput) (*rowOutput, error) {
	m, err := h.modelForAction(
		ctx,
		input.Slug,
		func(a Actions) bool { return a.Create },
		func(p Permissions) string { return p.Create },
	)
	if err != nil {
		return nil, err
	}
	db, err := h.db()
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("admin database is not attached"))
	}
	inst := m.newInstance()
	m2mIDs, body, err := splitM2M(ctx, m, input.Body)
	if err != nil {
		return nil, err
	}
	if err := applyWrite(ctx, m, inst, body, true); err != nil {
		return nil, err
	}
	cl := h.fileClaims(db)
	if err := h.acceptFiles(ctx, cl, m, inst, nil); err != nil {
		return nil, err
	}
	if err := h.writeFiles(ctx, cl, db, m, nil, inst, func(tx *gorm.DB) error {
		return persistWithM2M(ctx, tx, m, inst, m2mIDs, true, nil, nil)
	}); err != nil {
		return nil, err
	}
	h.recordWrite(ctx, auth.AuditAdminCreated, m, m.pkString(inst))
	return h.respond(ctx, m, rowWithM2M(m, inst, m2mIDs))
}

// respond is a single-row response, with its files resolved.
func (h *handlers) respond(ctx context.Context, m *registered, r row) (*rowOutput, error) {
	if err := h.resolveFiles(ctx, m, r); err != nil {
		return nil, err
	}
	return &rowOutput{Body: contract.Data[row]{Data: r}}, nil
}

func (h *handlers) getResource(ctx context.Context, input *itemInput) (*rowOutput, error) {
	m, err := h.modelForAction(
		ctx,
		input.Slug,
		func(a Actions) bool { return a.Detail },
		func(p Permissions) string { return p.View },
	)
	if err != nil {
		return nil, err
	}
	inst, err := h.loadByID(ctx, m, input.ID)
	if err != nil {
		return nil, err
	}
	return h.respond(ctx, m, m.toRow(inst))
}

func (h *handlers) updateResource(ctx context.Context, input *patchInput) (*rowOutput, error) {
	m, err := h.modelForAction(
		ctx,
		input.Slug,
		func(a Actions) bool { return a.Update },
		func(p Permissions) string { return p.Update },
	)
	if err != nil {
		return nil, err
	}
	inst, err := h.loadByID(ctx, m, input.ID)
	if err != nil {
		return nil, err
	}
	db, err := h.db()
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("admin database is not attached"))
	}
	// A model with an optimistic-lock version column takes the version-guarded
	// path. Register refuses a model that has both a version column and m2m
	// fields, so this path never needs to sync a join table.
	if m.version != nil {
		return h.updateVersioned(ctx, m, inst, input, db)
	}
	before := m.fileKeys(inst)
	m2mIDs, body, err := splitM2M(ctx, m, input.Body)
	if err != nil {
		return nil, err
	}
	// What the row stores before the PATCH: the write checks judge only the
	// columns the PATCH (or a model hook) changes, so a row holding a value
	// stored before a check (a zero instant, over-long text) stays editable,
	// whatever fields the form sends back unchanged (issues #443, #444).
	stored := database.StoredValues(db, inst)
	if err := applyWrite(ctx, m, inst, body, false); err != nil {
		return nil, err
	}
	cl := h.fileClaims(db)
	if err := h.acceptFiles(ctx, cl, m, inst, before); err != nil {
		return nil, err
	}
	if err := h.writeFiles(ctx, cl, db, m, before, inst, func(tx *gorm.DB) error {
		return persistWithM2M(ctx, database.ScopeEdit(tx, inst, stored), m, inst, m2mIDs, false, m.updateOmits(before, inst), m.fileFence(before))
	}); err != nil {
		return nil, err
	}
	h.recordWrite(ctx, auth.AuditAdminUpdated, m, input.ID)
	// The PATCH wrote the columns it changed; the row may hold another
	// request's change to the rest, so the response is the row as read back
	// after the write (a delete landing in between makes it a 404).
	fresh, err := h.loadByID(ctx, m, input.ID)
	if err != nil {
		return nil, err
	}
	return h.respond(ctx, m, rowWithM2M(m, fresh, m2mIDs))
}

// updateVersioned performs an optimistic-locking update for a model that carries
// an integer "version" column. The guard is the version read when the row was
// loaded, or a version supplied in the PATCH body when present (a stricter
// precondition based on what the client last saw). The UPDATE bumps the version
// and matches on the old value, so two concurrent PATCHes cannot both win: the
// loser matches zero rows and gets a 409 instead of a silent last-write-wins.
func (h *handlers) updateVersioned(ctx context.Context, m *registered, inst any, input *patchInput, db *gorm.DB) (*rowOutput, error) {
	expected := m.version.get(inst)
	before := m.fileKeys(inst)
	body := input.Body
	if raw, ok := body[m.version.name]; ok {
		cv, err := asInt64(raw)
		if err != nil {
			return nil, contract.WithContext(ctx, contract.Validation(
				"The request contains invalid fields.",
				map[string][]string{m.version.name: {"must be an integer"}},
			))
		}
		expected = cv
		body = withoutKey(body, m.version.name)
	}
	// What the row stores before the PATCH: the write checks judge only the
	// columns the PATCH (or a model hook) changes, so a row holding a value
	// stored before a check (a zero instant, over-long text) stays editable,
	// whatever fields the form sends back unchanged (issues #443, #444).
	stored := database.StoredValues(db, inst)
	if err := applyWrite(ctx, m, inst, body, false); err != nil {
		return nil, err
	}
	cl := h.fileClaims(db)
	if err := h.acceptFiles(ctx, cl, m, inst, before); err != nil {
		return nil, err
	}
	m.version.set(inst, expected+1)
	if err := h.writeFiles(ctx, cl, db, m, before, inst, func(tx *gorm.DB) error {
		res := database.ScopeEdit(tx, inst, stored).WithContext(ctx).
			Model(inst).
			Where(clause.Eq{Column: clause.Column{Name: m.version.column}, Value: wideint.Arg(tx, inst, m.version.column, expected)}).
			Clauses(clause.Where{Exprs: m.fileFence(before)}).
			Select("*").
			Omit(withAssociations(m.updateOmits(before, inst))...).
			Updates(inst)
		if res.Error != nil {
			return database.MapPersistError(ctx, res.Error, "resource already exists", "persist resource")
		}
		if res.RowsAffected == 0 {
			// The row was deleted since the load: a 404.
			if err := rowGone(ctx, tx, m, inst); err != nil {
				return err
			}
			// The version moved, or a file did (the fence): rolls back the
			// file claims too, the new file abandoned, the old one kept.
			return contract.WithContext(ctx, contract.Conflict(
				"The resource was modified by another request; reload and retry."))
		}
		return nil
	}); err != nil {
		return nil, err
	}
	h.recordWrite(ctx, auth.AuditAdminUpdated, m, input.ID)
	fresh, err := h.loadByID(ctx, m, input.ID)
	if err != nil {
		return nil, err
	}
	return h.respond(ctx, m, m.toRow(fresh))
}

// withoutKey returns a shallow copy of body without key.
func withoutKey(body map[string]any, key string) map[string]any {
	out := make(map[string]any, len(body))
	for k, v := range body {
		if k == key {
			continue
		}
		out[k] = v
	}
	return out
}

func (h *handlers) deleteResource(ctx context.Context, input *itemInput) (*deleteOutput, error) {
	m, err := h.modelForAction(
		ctx,
		input.Slug,
		func(a Actions) bool { return a.Delete },
		func(p Permissions) string { return p.Delete },
	)
	if err != nil {
		return nil, err
	}
	inst, err := h.loadByID(ctx, m, input.ID)
	if err != nil {
		return nil, err
	}
	db, err := h.db()
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("admin database is not attached"))
	}
	// Gombit deletes physically (#220, ADR-019): database.Delete issues a real
	// DELETE even for a gorm.Model row, so the database enforces RESTRICT in one
	// statement (a referenced row errors, mapped to 409 by MapDeleteError) and
	// actually executes a declared CASCADE / SET NULL. There is no app-layer
	// pre-scan to race: the invariant is the database constraint itself.
	// The record's files are released in the delete's transaction and
	// deleted once it has committed.
	// The delete is fenced on the file keys it loaded: a file attached or
	// replaced meanwhile makes it a 409 rather than strand that file.
	before := m.fileKeys(inst)
	if err := h.writeFiles(ctx, h.fileClaims(db), db, m, before, nil, func(tx *gorm.DB) error {
		fence := m.fileFence(before)
		q := tx
		if len(fence) > 0 {
			q = tx.Clauses(clause.Where{Exprs: fence})
		}
		n, err := database.Delete(ctx, q, inst)
		if err == nil && n == 0 && len(fence) > 0 {
			return errFileRace(ctx)
		}
		return err
	}); err != nil {
		var env *contract.ErrorEnvelope
		if errors.As(err, &env) {
			return nil, err // a 409 the claims or the fence already decided
		}
		return nil, database.MapDeleteError(ctx, err, "resource is still referenced by other records", "delete resource")
	}
	h.recordWrite(ctx, auth.AuditAdminDeleted, m, input.ID)
	return &deleteOutput{Body: contract.Data[deleteResult]{Data: deleteResult{OK: true}}}, nil
}

// recordWrite records a committed admin write in the security audit trail
// (AUTH-7): the admin who made it (the session's user), the model's slug
// and the record's primary key, and the request. It runs where the write
// committed, before any read-back or response work, so a failure after the
// commit (a reload, file URLs, a cancelled request) does not lose the
// event; a failure to record it is logged, and is not the request's.
func (h *handlers) recordWrite(ctx context.Context, action auth.AuditAction, m *registered, id string) {
	if h.audit == nil {
		return
	}
	h.audit(ctx, auth.AuditEvent{Action: action, TargetType: m.meta.Slug, TargetID: id})
}

func (h *handlers) modelForAction(
	ctx context.Context,
	slug string,
	enabled func(Actions) bool,
	permission func(Permissions) string,
) (*registered, error) {
	m, ok := h.reg.get(slug)
	if !ok {
		return nil, contract.WithContext(ctx, contract.NotFound("unknown model"))
	}
	if !enabled(m.actions) {
		return nil, contract.WithContext(ctx, contract.Authorization("action disabled"))
	}
	if err := h.requirePermission(ctx, permission(m.meta.Permissions)); err != nil {
		return nil, err
	}
	return m, nil
}

func (h *handlers) loadByID(ctx context.Context, m *registered, id string) (any, error) {
	db, err := h.db()
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("admin database is not attached"))
	}
	pk, err := coercePathID(id, m.pkType)
	if err != nil {
		return nil, contract.WithContext(ctx, contract.NotFound("unknown resource"))
	}
	inst := m.newInstance()
	q := withM2MPreloads(db.WithContext(ctx), m)
	err = q.Where(clause.Eq{Column: clause.Column{Name: m.pkColumn}, Value: wideint.Arg(q, inst, m.pkColumn, pk)}).First(inst).Error
	if err != nil {
		return nil, database.MapLoadError(ctx, err, "unknown resource", "load resource")
	}
	return inst, nil
}

// withM2MPreloads preloads every many-to-many association so toRow can read the
// related primary keys off the loaded rows.
func withM2MPreloads(q *gorm.DB, m *registered) *gorm.DB {
	for _, b := range m.m2m {
		q = q.Preload(b.assoc)
	}
	for _, b := range m.hasMany {
		q = q.Preload(b.assoc)
	}
	return q
}

// splitM2M separates many-to-many id lists (validated against the related
// primary key type) from the scalar body applyWrite handles.
func splitM2M(ctx context.Context, m *registered, body map[string]any) (ids map[string][]any, rest map[string]any, err error) {
	ids = map[string][]any{}
	if len(m.m2m) == 0 {
		return ids, body, nil
	}
	byName := make(map[string]*m2mBinding, len(m.m2m))
	for _, b := range m.m2m {
		byName[b.name] = b
	}
	rest = make(map[string]any, len(body))
	for k, v := range body {
		b, ok := byName[k]
		if !ok {
			rest[k] = v
			continue
		}
		// A read-only m2m field is not writable — enforce it here, because the
		// id list is split out before applyWrite (which is where the read-only
		// 422 normally happens for scalar fields).
		if f, ok := m.field(k); ok && f.ReadOnly {
			return nil, nil, contract.WithContext(ctx, contract.Validation(
				"The request contains invalid fields.",
				map[string][]string{k: {"field is read-only"}},
			))
		}
		coerced, cerr := coerceM2MIDs(v, b.relatedPKType)
		if cerr != nil {
			return nil, nil, contract.WithContext(ctx, contract.Validation(
				"The request contains invalid fields.",
				map[string][]string{k: {cerr.Error()}},
			))
		}
		ids[k] = coerced
	}
	return ids, rest, nil
}

// persistWithM2M writes the base row and syncs the many-to-many join tables in
// a single transaction, so a bad related id (a 422 from the sync) rolls back the
// parent insert/update instead of leaving an orphan row. An update for a model
// with no m2m fields writes directly (no transaction needed); a create always
// runs in a transaction, because the key check after the INSERT has to roll the
// row back when a model hook wrote a key the admin cannot address.
// An update leaves the omit columns out of its write (registered.updateOmits)
// and, for a model with file fields, writes only while the record's file
// columns still hold the keys it loaded (fence: registered.fileFence), a
// 409 otherwise.
func persistWithM2M(ctx context.Context, db *gorm.DB, m *registered, inst any, ids map[string][]any, creating bool, omit []string, fence []clause.Expression) error {
	write := func(tx *gorm.DB) error {
		var perr error
		switch {
		case creating:
			if perr = tx.WithContext(ctx).Create(inst).Error; perr == nil {
				// Judge the key the INSERT wrote, not the one the request
				// read: a model hook can set the primary key, and a row the
				// admin cannot address must not be stored (issue #695).
				// Returning the same validation envelope rolls the insert
				// back, because a create runs in a transaction (below).
				if m.meta.PK != "" {
					if msg := unaddressableKey(m.pkString(inst)); msg != "" {
						perr = contract.WithContext(ctx, contract.Validation(
							"The request contains invalid fields.",
							map[string][]string{m.meta.PK: {msg}},
						))
					}
				}
			}
		case len(fence) > 0:
			perr = updateFenced(ctx, tx, m, inst, omit, fence)
		default:
			perr = updateRow(ctx, tx, m, inst, omit)
		}
		var env *contract.ErrorEnvelope
		if errors.As(perr, &env) {
			return perr
		}
		if perr != nil {
			return database.MapPersistError(ctx, perr, "resource already exists", "persist resource")
		}
		return syncM2M(ctx, tx, m, inst, ids)
	}
	if len(m.m2m) == 0 && !creating {
		return write(db)
	}
	// A create always takes a transaction: the key check after Create has to
	// roll the insert back when a model hook wrote a key the admin cannot
	// address (issue #695).
	return db.WithContext(ctx).Transaction(write)
}

// syncM2M syncs each submitted many-to-many association's join table. Fields
// omitted from the request are left untouched (partial update).
func syncM2M(ctx context.Context, db *gorm.DB, m *registered, inst any, ids map[string][]any) error {
	for _, b := range m.m2m {
		vals, ok := ids[b.name]
		if !ok {
			continue
		}
		if err := b.sync(ctx, db, inst, vals); err != nil {
			return err
		}
	}
	return nil
}

// rowWithM2M builds the response row, overwriting synced relation fields with
// the ids just written (the loaded instance's association slice is stale after
// a sync).
func rowWithM2M(m *registered, inst any, ids map[string][]any) row {
	out := m.toRow(inst)
	for name, vals := range ids {
		list := make([]any, len(vals))
		copy(list, vals)
		out[name] = list
	}
	return out
}

func (h *handlers) db() (*gorm.DB, error) {
	if h.host == nil || h.host.DB() == nil {
		return nil, errors.New("admin: nil database")
	}
	return h.host.DB(), nil
}

func applyWrite(ctx context.Context, m *registered, inst any, body map[string]any, creating bool) error {
	if body == nil {
		body = map[string]any{}
	}
	fields := map[string][]string{}
	seen := map[string]struct{}{}
	for name, raw := range body {
		f, ok := m.field(name)
		if !ok {
			fields[name] = []string{"unknown field"}
			continue
		}
		if f.ReadOnly || (f.Type == TypeRelation && f.Related != nil && f.Related.Kind == RelHasMany) {
			fields[name] = []string{"field is read-only"}
			continue
		}
		// A manual primary key is writable on create. On update the loaded
		// row already has the key; a different value would make Save insert
		// a second row. The same value is left as loaded.
		if !creating && m.meta.PK != "" && name == m.meta.PK {
			same, err := sameAsStored(f, inst, raw)
			if err != nil {
				fields[name] = []string{err.Error()}
				continue
			}
			if !same {
				fields[name] = []string{"cannot be changed"}
			}
			continue
		}
		if creating && m.meta.PK != "" && name == m.meta.PK && f.Required && blankRaw(raw) {
			fields[name] = []string{"is required"}
			continue
		}
		// A file field's blank key ("" or a file object with an empty key)
		// is no file: null, which a required field refuses below. An empty
		// key is never stored (nor does it clear a required file).
		if f.Type == TypeFile || f.Type == TypeImage {
			raw = blankFileToNil(raw)
		}
		// Write-only values are omitted from the row, so a blank update is
		// "leave the stored value". Required applies on create only: an edit
		// must be able to change another column without resubmitting the secret,
		// and "" must not clear it.
		if f.WriteOnly && (raw == nil || raw == "") {
			if creating && f.Required {
				fields[name] = []string{"is required"}
			}
			continue
		}
		// A pointer column stores null for a blank the format or pattern
		// rejects. A plain string keeps "" and fails that check below.
		if s, ok := raw.(string); ok && s == "" && !f.Required && f.blankToNull() {
			raw = nil
		}
		if raw == nil && creating && f.Default != "" {
			if msg := constraintMessage(f.Field, f.Default); msg != "" {
				fields[name] = []string{msg}
				continue
			}
			if err := f.set(inst, f.Default); err != nil {
				fields[name] = []string{err.Error()}
				continue
			}
			seen[name] = struct{}{}
			continue
		}
		if raw == nil && f.Required {
			fields[name] = []string{"is required"}
			continue
		}
		// The admin's form sends an integer as a JSON number, which beyond
		// ±(2^53-1) arrives rounded and is refused. One equal to the row's
		// stored value rounded the same way is the form sending it back
		// unchanged: the stored value is kept (issue #448).
		if !creating && unchangedRoundedInteger(f, inst, raw) {
			seen[name] = struct{}{}
			continue
		}
		if msg := constraintMessage(f.Field, raw); msg != "" {
			fields[name] = []string{msg}
			continue
		}
		if msg := writtenTextProblem(f, inst, raw, creating); msg != "" {
			fields[name] = []string{msg}
			continue
		}
		if err := f.set(inst, raw); err != nil {
			fields[name] = []string{err.Error()}
			continue
		}
		seen[name] = struct{}{}
	}
	if creating {
		for i := range m.fields {
			f := &m.fields[i]
			if f.ReadOnly {
				continue
			}
			if _, ok := seen[f.Name]; ok {
				continue
			}
			if _, ok := fields[f.Name]; ok {
				continue
			}
			if f.Default != "" {
				if msg := constraintMessage(f.Field, f.Default); msg != "" {
					fields[f.Name] = []string{msg}
					continue
				}
				if err := f.set(inst, f.Default); err != nil {
					fields[f.Name] = []string{err.Error()}
					continue
				}
				seen[f.Name] = struct{}{}
				continue
			}
			if !f.Required {
				continue
			}
			fields[f.Name] = []string{"is required"}
		}
		for _, name := range m.serverRequired {
			if _, ok := fields[name]; ok {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			fields[name] = []string{"is set by the server and cannot be stored empty"}
		}
		// A row is addressed by the {id} path segment, and the router matches
		// on the decoded path, so a key with "/" arrives as two segments and
		// never reaches the detail, update or delete route: a row that can be
		// listed but not opened, edited or deleted (issue #695). "." and ".."
		// are one segment, but a URL parser removes dot segments before the
		// request is sent, so no client can address them either. This is the
		// cheap refusal of the value the request or a field default supplies;
		// persistWithM2M checks the key a model hook writes as well.
		if m.meta.PK != "" {
			if _, flagged := fields[m.meta.PK]; !flagged {
				if msg := unaddressableKey(m.pkString(inst)); msg != "" {
					fields[m.meta.PK] = []string{msg}
				}
			}
		}
	}
	if len(fields) > 0 {
		return contract.WithContext(ctx, contract.Validation("The request contains invalid fields.", fields))
	}
	return nil
}

// unaddressableKey names why the admin cannot reach a row by this primary key
// value, or "" when it can. Every detail, update and delete path names the row
// by the {id} segment and the router matches on the decoded path: a "/" makes
// two segments and matches none of those routes, while "." and ".." are one
// segment that a URL parser following WHATWG or RFC 3986 removes before the
// request is sent (issue #695).
func unaddressableKey(key string) string {
	switch {
	case strings.Contains(key, "/"):
		return `must not contain "/": the admin addresses the row by a single URL path segment`
	case key == "." || key == "..":
		return `must not be "." or "..": a URL parser removes that segment`
	}
	return ""
}

// writtenTextProblem refuses a NUL byte or invalid UTF-8 in a string the
// request writes (database.TextProblem; issue #444). The database's text check
// refuses it too, but only in a column whose Go value it sees as text: not in
// a type with its own driver.Valuer, which this check still covers. A value
// the row already stores, sent back unchanged by the admin's form, is not
// judged again (database.ScopeEdit's rule).
func writtenTextProblem(f *resolvedField, inst any, raw any, creating bool) string {
	s, ok := raw.(string)
	if !ok || (f.Type != TypeString && f.Type != TypeText) {
		return ""
	}
	msg := database.TextProblem(s)
	if msg == "" || creating {
		return msg
	}
	if same, err := sameAsStored(f, inst, raw); err == nil && same {
		return ""
	}
	return msg
}

func blankRaw(raw any) bool {
	if raw == nil {
		return true
	}
	s, ok := raw.(string)
	return ok && s == ""
}

// sameAsStored reports whether raw is the value already on inst, comparing the
// coerced text exactly. A uuid over a uuid.UUID is coerced to the canonical
// lower case it is stored in, so any spelling of the stored key is the same; a
// uuid over a string, like any string key, keeps its case, as its lookups do
// (issue #457).
func sameAsStored(f *resolvedField, inst any, raw any) (bool, error) {
	if f == nil || f.get == nil {
		return false, nil
	}
	coerced, err := coerceValue(raw, f.valueType())
	if err != nil {
		return false, err
	}
	return fmt.Sprint(f.get(inst)) == fmt.Sprint(coerced), nil
}

// blankToNull is true when "" cannot be stored in this column and the Go
// field is already a pointer, so null is the blank. The format check is
// field.FormatRejects, Huma's validateFormat for every format that
// function knows. A non-pointer string stays "" and constraintMessage
// rejects it when the value is illegal.
func (f *resolvedField) blankToNull() bool {
	if !f.pointer || f.Type != TypeString {
		return false
	}
	if field.FormatRejects(f.Format, "") {
		return true
	}
	return patternRejectsEmpty(f.Pattern)
}

func applySearch(ctx context.Context, q *gorm.DB, m *registered, term string) (*gorm.DB, error) {
	// Resolve the registered search field names to columns, then delegate the
	// LIKE building to the shared database.Search so the admin and the generated
	// list handler cannot drift on search behavior.
	cols := make([]string, 0, len(m.meta.Search))
	for _, name := range m.meta.Search {
		if col, ok := m.columnFor(name); ok {
			cols = append(cols, col)
		}
	}
	return database.Search(ctx, q, cols, term)
}

func applyFilters(ctx context.Context, q *gorm.DB, m *registered, values interface{ Get(string) string }) (*gorm.DB, error) {
	if values == nil {
		return q, nil
	}
	for _, name := range m.meta.Filter {
		f, ok := m.field(name)
		if !ok || f.column == "" {
			continue
		}
		raw := values.Get(name)
		val, err := coerceFilter(raw, f.valueType())
		if err != nil {
			return nil, contract.WithContext(ctx, contract.Validation("The request contains invalid fields.", map[string][]string{
				name: {err.Error()},
			}))
		}
		if val == nil {
			continue
		}
		q = q.Where(clause.Eq{Column: clause.Column{Name: f.column}, Value: wideint.Arg(q, q.Statement.Model, f.column, val)})
	}
	return q, nil
}

func applyOrdering(q *gorm.DB, m *registered, ordering string) (*gorm.DB, error) {
	// Share the `?ordering=<field>` / `-<field>` spelling with the generated list
	// handler via database.ParseOrdering; the admin keeps its own field-name
	// allowlist + column resolution (registry-driven, so names differ from
	// columns). Every list ends on the primary key, the default order and the
	// tiebreaker after a requested one: without it LIMIT/OFFSET pages have no
	// defined order on PostgreSQL/MySQL and a row can repeat or vanish
	// between pages (issue #455).
	name, desc := database.ParseOrdering(ordering)
	if name == "" {
		return orderByPK(q, m, "", false), nil
	}
	allowed := false
	for _, n := range m.meta.Ordering {
		if n == name {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, errors.New("ordering is not allowed for this field")
	}
	col, ok := m.columnFor(name)
	if !ok {
		return nil, errors.New("ordering is not allowed for this field")
	}
	q = q.Order(clause.OrderByColumn{Column: clause.Column{Name: col}, Desc: desc})
	return orderByPK(q, m, col, desc), nil
}

// orderByPK appends the primary key in the requested ordering's direction
// (`created_at DESC, id DESC`, so one index on (created_at, id) serves both
// directions), unless the list is already ordered by it (ordered is the column
// a requested ordering used).
func orderByPK(q *gorm.DB, m *registered, ordered string, desc bool) *gorm.DB {
	if m.pkColumn == "" || m.pkColumn == ordered {
		return q
	}
	return q.Order(clause.OrderByColumn{Column: clause.Column{Name: m.pkColumn}, Desc: desc})
}

// updateRow writes an edit of a loaded row (issue #450). Under the PATCH's
// database.ScopeEdit only the columns the edit, or a model hook, changed are
// written, so a concurrent change to another column is not reverted, and
// never the row's associations (a has_many child moved or deleted meanwhile
// is not written back; many-to-many ids are synced by syncM2M). A row deleted
// since it was loaded is a 404, where Save would have inserted it again.
func updateRow(ctx context.Context, tx *gorm.DB, m *registered, inst any, omit []string) error {
	res := tx.WithContext(ctx).Model(inst).Select("*").Omit(withAssociations(omit)...).Updates(inst)
	if res.Error != nil || res.RowsAffected > 0 {
		return res.Error
	}
	// No row updated: deleted since the load, or matched but left unchanged
	// (MySQL counts such a row as not affected).
	return rowGone(ctx, tx, m, inst)
}

// rowGone is the 404 for an update that found no row because the row was
// deleted since it was loaded; nil when the row is still there.
func rowGone(ctx context.Context, tx *gorm.DB, m *registered, inst any) error {
	pk, ok := m.fieldByName[m.meta.PK]
	if !ok {
		return contract.WithContext(ctx, contract.NotFound("unknown resource"))
	}
	var n int64
	if err := tx.WithContext(ctx).Model(inst).
		Where(clause.Eq{Column: clause.Column{Name: m.pkColumn}, Value: pk.get(inst)}).
		Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return contract.WithContext(ctx, contract.NotFound("unknown resource"))
	}
	return nil
}

// withAssociations adds clause.Associations to an update's omitted columns:
// an admin edit writes the row's own columns only.
func withAssociations(omit []string) []string {
	return append(append(make([]string, 0, len(omit)+1), omit...), clause.Associations)
}

// updateFenced writes inst (the columns the edit changed, never its
// associations; see updateRow) while the record still matches fence
// (registered.fileFence). No matching row is a 404 when the row was deleted,
// else a 409, unless the row does match and the write merely changed nothing
// (MySQL reports such a row as unaffected).
func updateFenced(ctx context.Context, tx *gorm.DB, m *registered, inst any, omit []string, fence []clause.Expression) error {
	res := tx.WithContext(ctx).Model(inst).Clauses(clause.Where{Exprs: fence}).Select("*").Omit(withAssociations(omit)...).Updates(inst)
	if res.Error != nil || res.RowsAffected > 0 {
		return res.Error
	}
	// A row deleted since the load is a 404, not a file race.
	if err := rowGone(ctx, tx, m, inst); err != nil {
		return err
	}
	pk, ok := m.fieldByName[m.meta.PK]
	if !ok {
		return errFileRace(ctx)
	}
	var n int64
	if err := tx.WithContext(ctx).Model(inst).
		Clauses(clause.Where{Exprs: fence}).
		Where(clause.Eq{Column: clause.Column{Name: m.pkColumn}, Value: pk.get(inst)}).
		Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return errFileRace(ctx)
	}
	return nil
}

// blankFileToNil is nil for a file field's blank value: "", or a file object
// whose key is the string "". Anything else is returned as it is, a
// malformed object (no key, a null or non-string one) included, for
// coerceValue to refuse: a malformed request must never read as "remove the
// file".
func blankFileToNil(raw any) any {
	if obj, ok := raw.(map[string]any); ok {
		if key, ok := obj["key"].(string); ok && key == "" {
			return nil
		}
		return raw
	}
	if s, ok := raw.(string); ok && s == "" {
		return nil
	}
	return raw
}
