package resourcegen

import (
	"fmt"
	"strings"

	"gorm.io/gorm/schema"
)

// reservedOperationIDs are the Huma operation IDs the framework registers on
// the app's API before any generated resource mounts: auth in both modes, email
// verification, session management, password reset and change, email change,
// and the admin data plane (cookie mode).
//
// Huma keys operations by ID and panics at boot on a duplicate, so a resource
// that emits one of these produces an app that builds cleanly and then dies on
// start — the collision `make resource` could not see at generation time (#579).
// reserved_test.go mounts the real surfaces on a Huma API and asserts this list
// covers every ID they register, so it cannot fall behind them.
var reservedOperationIDs = map[string]struct{}{
	// Auth, both bearer and cookie modes.
	"register": {}, "login": {}, "refresh": {}, "logout": {}, "get-me": {},
	// Auth, cookie mode only.
	"csrf": {},
	// Auth: email verification (AUTH-1) and session management (AUTH-5).
	"auth-verify-email": {}, "auth-resend-email-verification": {},
	"auth-list-sessions": {}, "auth-revoke-session": {}, "auth-revoke-sessions": {},
	// Auth: password reset (AUTH-2) and password change (AUTH-3).
	"auth-request-password-reset": {}, "auth-reset-password": {},
	"auth-change-password": {},
	// Auth: email change (AUTH-4).
	"auth-request-email-change": {}, "auth-confirm-email-change": {},
	// Auth: account state (AUTH-6).
	"auth-disable-user": {}, "auth-enable-user": {},
	// Auth: multi-factor authentication (AUTH-9).
	"auth-mfa-status": {}, "auth-mfa-totp-enroll": {}, "auth-mfa-totp-confirm": {},
	"auth-mfa-recovery-codes": {}, "auth-mfa-disable": {}, "auth-mfa-reset": {},
	// Auth: external identity (AUTH-10), mounted with an identity provider.
	"auth-external-providers": {}, "auth-external-login": {}, "auth-external-link": {},
	"auth-external-callback": {}, "auth-external-exchange": {}, "auth-external-identities": {},
	"auth-external-unlink": {},
	// Admin data plane (cookie mode).
	"admin-meta-list": {}, "admin-meta-get": {},
	"admin-resource-list": {}, "admin-resource-create": {}, "admin-resource-get": {},
	"admin-resource-update": {}, "admin-resource-delete": {}, "admin-resource-upload": {},
}

// IsReservedOperationID reports whether the framework registers id itself, so a
// generated resource must not.
func IsReservedOperationID(id string) bool {
	_, reserved := reservedOperationIDs[id]
	return reserved
}

// The operation IDs a generated resource registers, in one place so the handler
// generator and the collision check cannot drift apart. Their shapes match the
// legacy path: list is plural (list-books), get/create singular (get-book,
// create-book).
func listOperationID(name ResourceName) string   { return "list-" + name.Kebab }
func getOperationID(name ResourceName) string    { return "get-" + name.Package }
func createOperationID(name ResourceName) string { return "create-" + name.Package }

func uploadOperationID(name ResourceName, jsonName string) string {
	return "upload-" + name.Package + "-" + strings.ReplaceAll(jsonName, "_", "-")
}

// resourceOperationIDs returns every Huma operation ID a resource registers for
// the given fields, in mount order.
//
// Both storage kinds count: `file` and `image` columns are equally
// storage-backed, so the handler registers `upload-<package>-<field>` for each
// one the create request accepts (modelhandler.go iterates modelResource's
// File-backed fields).
//
// A file or image field is included even when the create request does not accept
// it: `InRequest` is resolved later in planning, and the framework registers no
// `upload-*` ID today. Over-reporting a future collision is the safer error for a
// check that fails closed.
func resourceOperationIDs(name ResourceName, fields []Field) []string {
	ids := []string{listOperationID(name), getOperationID(name), createOperationID(name)}
	for _, f := range fields {
		if f.Type == FieldFile || f.Type == FieldImage {
			ids = append(ids, uploadOperationID(name, f.JSONName))
		}
	}
	return ids
}

// checkReservedOperationIDs fails when a resource would register an operation ID
// the framework already owns. make resource calls it while planning, before
// anything is written: the collision is otherwise invisible until the generated
// app boots and Huma panics on the duplicate ID.
func checkReservedOperationIDs(name ResourceName, fields []Field) error {
	for _, id := range resourceOperationIDs(name, fields) {
		if IsReservedOperationID(id) {
			return fmt.Errorf("resourcegen: resource name %q generates operation ID %q, which the framework registers itself; choose another name", name.Input, id)
		}
	}
	return nil
}

// migrationBookkeeping is reservedTables' owner for the tables Gombit and
// Atlas record applied migrations in (migrations.BookkeepingTables), which no
// model of the framework declares.
const migrationBookkeeping = "migration bookkeeping"

// reservedTables are the tables the framework keeps in an application's
// database, by the model that declares each: the auth and storage claim
// models' own tables, their many-to-many join tables, and the migration
// bookkeeping.
//
// A generated model on one of these builds. GORM and Atlas then define the
// table from both models, or from the resource's alone, so the framework's
// columns are missing and register and login fail, or the next migration
// rebuilds the table without them (#468). reserved_internal_test.go holds the
// list to what GORM reads from the framework's models, both ways.
var reservedTables = map[string]string{
	"users":                  "auth.User",
	"auth_user_groups":       "auth.User",
	"auth_user_permissions":  "auth.User",
	"refresh_tokens":         "auth.RefreshToken",
	"groups":                 "auth.Group",
	"auth_group_permissions": "auth.Group",
	"permissions":            "auth.Permission",
	"auth_one_time_tokens":   "auth.OneTimeToken", // #nosec G101 -- a table name, not a credential.
	"auth_audit_events":      "auth.AuditEvent",
	"auth_totp_factors":      "auth.TOTPFactor",
	"auth_recovery_codes":    "auth.RecoveryCode",
	"auth_identity_links":    "auth.IdentityLink",
	"storage_claims":         "storage/claims.Claim",
	"framework_migrations":   migrationBookkeeping,
	"atlas_schema_revisions": migrationBookkeeping,
}

// resourceTables returns every table a resource's model creates: its own,
// which GORM names after the type (not the package, which can spell it
// differently: AuthTOTPFactor), then a join table for each many_to_many field.
func resourceTables(name ResourceName, fields []Field) []string {
	tables := []string{schema.NamingStrategy{}.TableName(name.TypeName)}
	for _, f := range fields {
		if f.Type == FieldManyToMany {
			tables = append(tables, f.joinTable(name.Package))
		}
	}
	return tables
}

// checkReservedTables fails when a resource's model would take over a table
// the framework owns. Like checkReservedOperationIDs it runs while planning,
// before anything is written.
func checkReservedTables(name ResourceName, fields []Field) error {
	for i, table := range resourceTables(name, fields) {
		owner, reserved := reservedTables[table]
		if !reserved {
			continue
		}
		if i > 0 {
			return fmt.Errorf("resourcegen: a many_to_many field of resource %q makes the join table %q, which belongs to the framework (%s); choose another resource or field name", name.Input, table, owner)
		}
		return fmt.Errorf("resourcegen: resource name %q maps to table %q, which belongs to the framework (%s); choose another name", name.Input, table, owner)
	}
	return nil
}
