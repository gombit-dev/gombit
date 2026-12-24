import type { FieldMeta, Row } from "./api/types";
import { asFileValue, fileBodyValue, fileLabel, isFileField } from "./files";

export function isHasMany(field: FieldMeta): boolean {
  return field.type === "relation" && field.related?.kind === "has_many";
}

export function isManyToMany(field: FieldMeta): boolean {
  return field.type === "relation" && field.related?.kind === "many_to_many";
}

export function isBelongsTo(field: FieldMeta): boolean {
  const kind = field.related?.kind;
  return field.type === "relation" && (kind === "belongs_to" || kind === "one_to_one");
}

/** RelId is a related primary key: a number (integer PK) or a string (uuid /
 * string PK). */
export type RelId = number | string;

/** toRelId keeps a related primary key as it was given: a number stays a
 * number, and a string (the picker's option value, a uuid, a string key such
 * as "007" or "US") stays that string. The server coerces it to the key
 * column's type; parsing a numeric-looking string here turned "007" into 7
 * and "1e3" into 1000 for a string key (issue #452). */
export function toRelId(raw: unknown): RelId {
  if (typeof raw === "number") {
    return raw;
  }
  return String(raw).trim();
}

/**
 * toIdList turns a form value into the id list a many_to_many field submits,
 * each id kept as given (see toRelId): the server coerces it to the related
 * key's type. Only null / undefined / empty entries are dropped — a string id
 * is never silently coerced away (which would wipe the join table for
 * string-keyed related models).
 */
export function toIdList(raw: unknown): RelId[] {
  if (!Array.isArray(raw)) {
    return [];
  }
  const out: RelId[] = [];
  for (const v of raw) {
    if (v === null || v === undefined) {
      continue;
    }
    if (typeof v === "number") {
      if (!Number.isNaN(v)) {
        out.push(v);
      }
      continue;
    }
    const s = String(v).trim();
    if (s === "") {
      continue;
    }
    out.push(s); // kept as given; the server coerces it to the key type
  }
  return out;
}

/** RelationOption is a picker choice: the primary key (as a string value) and a
 * human label. */
export type RelationOption = { value: string; label: string };

/**
 * relationOptions maps related list rows to picker options. The label comes from
 * the `label_field` key of the row JSON — which is the related model's field
 * name (json tag / registered name), not its SQL column — falling back to the
 * primary key when the label field is absent.
 */
export function relationOptions(rows: Row[], pkField: string, labelField: string): RelationOption[] {
  return rows
    .filter((r) => r[pkField] != null)
    .map((r) => {
      const value = String(r[pkField]);
      return {
        value,
        label: labelField && r[labelField] != null ? String(r[labelField]) : value,
      };
    });
}

/**
 * relationListQuery builds the list query for a relation picker page. The
 * `search` term is only sent when the related model actually supports search
 * (has a configured Search); otherwise the picker filters the loaded page
 * client-side and a stray `search` would be a no-op that hides valid rows.
 */
export function relationListQuery(
  searchable: boolean,
  search: string,
  pageSize: number,
): Record<string, string | number> {
  const query: Record<string, string | number> = { per_page: pageSize };
  if (searchable && search) {
    query.search = search;
  }
  return query;
}

export function isWritable(field: FieldMeta): boolean {
  return !field.readonly && !isHasMany(field);
}

export function writableFields(fields: FieldMeta[]): FieldMeta[] {
  return fields.filter(isWritable);
}

export function formatCell(value: unknown, field?: FieldMeta): string {
  if (value === null || value === undefined) {
    return "";
  }
  if (typeof value === "boolean") {
    return value ? "yes" : "no";
  }
  if (isFileField(field)) {
    return fileLabel(value);
  }
  if (typeof value === "object") {
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }
  const text = String(value);
  const label = field?.choices?.find((choice) => choice.value === text)?.label;
  if (label && label !== text) {
    // The label is the display. The stored value stays visible because
    // list filters compare that token, not the label.
    return `${label} (${text})`;
  }
  return text;
}

export function emptyFormValue(field: FieldMeta): unknown {
  if (field.default !== undefined && field.default !== "") {
    if (field.type === "boolean") {
      return field.default === "true";
    }
    if (field.type === "integer" || field.type === "float") {
      return Number(field.default);
    }
    return field.default;
  }
  if (field.type === "boolean") {
    if (field.writeonly) {
      return null;
    }
    return false;
  }
  if (isManyToMany(field) || isHasMany(field)) {
    return [];
  }
  if (field.type === "json") {
    return "";
  }
  if (isFileField(field)) {
    return null;
  }
  return "";
}

export function rowToFormValues(row: Row, fields: FieldMeta[], version?: string): Row {
  const values: Row = {};
  for (const field of fields) {
    const raw = row[field.name];
    values[field.name] = valueToForm(field, raw);
  }
  // The optimistic-lock version rides on the row like the primary key, even
  // when the model lists no field for it (#696). Keep the loaded value so
  // editBody can send the guard whatever Options.Fields says; it is not a
  // form field, so no default or empty value is filled in for it.
  if (version && row[version] !== undefined && row[version] !== null) {
    values[version] = row[version];
  }
  return values;
}

/**
 * changedFieldNames are the writable fields whose form value differs from the
 * value the form was loaded with: what an edit changed, however the value was
 * set (typed, picked, uploaded). An edit sends only these, so a field the
 * operator did not touch is not written back through the form's lossy
 * representation (a datetime to the minute, an integer past 2^53 rounded by
 * JSON.parse; issue #454).
 */
export function changedFieldNames(values: Row, loaded: Row, fields: FieldMeta[]): Set<string> {
  const changed = new Set<string>();
  for (const field of writableFields(fields)) {
    if (!sameFormValue(field, values[field.name], loaded[field.name])) {
      changed.add(field.name);
    }
  }
  return changed;
}

/**
 * sameFormValue compares a field's form value with the loaded one. A number
 * input holds what was typed as a string and the loaded value as a number.
 * An integer compares exactly (BigInt) with the value the form showed: past
 * 2^53 the loaded number is already rounded, so typing it back is no change
 * (sending it would write the rounded neighbor), while any other digits are
 * one, even digits a float would round onto the same number. A float
 * compares by value. A relation compares by key as the picker matches it
 * (the string form, so a loaded 5 and a picked "5" are the same), a
 * many_to_many as a set of keys, order aside.
 */
function sameFormValue(field: FieldMeta, value: unknown, loaded: unknown): boolean {
  if (isBelongsTo(field)) {
    return relIdKey(value) === relIdKey(loaded);
  }
  if (isManyToMany(field)) {
    const a = relIdKeys(value);
    const b = relIdKeys(loaded);
    return a.length === b.length && a.every((id, i) => id === b[i]);
  }
  if (field.type === "integer") {
    const a = exactInteger(value);
    const b = exactInteger(loaded);
    if (a !== null && b !== null) {
      return a === b;
    }
  }
  if (field.type === "float" && !isEmptyFormValue(value) && !isEmptyFormValue(loaded)) {
    const a = Number(value);
    const b = Number(loaded);
    if (!Number.isNaN(a) && !Number.isNaN(b)) {
      return a === b;
    }
  }
  return JSON.stringify(value ?? null) === JSON.stringify(loaded ?? null);
}

/**
 * relIdKey is a related key as the picker matches on it: the string form,
 * so the number a row loads (5) and the string option the picker emits ("5",
 * kept as given since #452) are the same key. Empty is "".
 */
function relIdKey(v: unknown): string {
  return v === null || v === undefined ? "" : String(v).trim();
}

/** relIdKeys is a many_to_many value as a sorted set of keys: order is no change. */
function relIdKeys(v: unknown): string[] {
  if (!Array.isArray(v)) {
    return [];
  }
  return [...new Set(v.map(relIdKey).filter((k) => k !== ""))].sort();
}

/** exactInteger is an integer form value as a BigInt, or null if it is none. */
function exactInteger(v: unknown): bigint | null {
  if (typeof v === "number") {
    return Number.isInteger(v) ? BigInt(v) : null;
  }
  if (typeof v === "string" && /^\s*-?\d+\s*$/.test(v)) {
    return BigInt(v.trim());
  }
  return null;
}

/**
 * editBody is the PATCH an edit sends: the fields it changed
 * (changedFieldNames), plus the model's optimistic-lock version as the form
 * loaded it, whether or not the version field is writable. The server guards
 * the update on that version, so a concurrent edit is a 409, not a silent
 * overwrite (issue #454).
 */
export function editBody(values: Row, loaded: Row, model: { fields: FieldMeta[]; version?: string }): {
  body: Row;
  jsonErrors: Record<string, string>;
} {
  const only = changedFieldNames(values, loaded, model.fields);
  const out = formValuesToBody(values, model.fields, only);
  if (model.version && loaded[model.version] !== undefined && loaded[model.version] !== null) {
    out.body[model.version] = loaded[model.version];
  }
  return out;
}

export function formValuesToBody(
  values: Row,
  fields: FieldMeta[],
  only?: Set<string>,
): { body: Row; jsonErrors: Record<string, string> } {
  const body: Row = {};
  const jsonErrors: Record<string, string> = {};
  for (const field of writableFields(fields)) {
    if (only && !only.has(field.name)) {
      continue; // an edit sends what it changed (changedFieldNames)
    }
    const raw = values[field.name];
    if (field.writeonly && field.type === "boolean") {
      if (raw !== true && raw !== false) {
        continue;
      }
    } else if (field.writeonly && isEmptyFormValue(raw)) {
      continue;
    }
    if (isManyToMany(field)) {
      // Send the id list so the data plane syncs the join table. An empty
      // list clears the relation; omission is not possible from the form.
      body[field.name] = toIdList(raw);
      continue;
    }
    if (isBelongsTo(field)) {
      // Send the selected foreign key (preserving its type), or null to clear.
      body[field.name] = isEmptyFormValue(raw) ? null : toRelId(raw);
      continue;
    }
    if (isFileField(field)) {
      // The key of the file (kept or just uploaded), or null to remove it.
      body[field.name] = fileBodyValue(raw);
      continue;
    }
    if (field.type === "json") {
      const text = raw === undefined || raw === null ? "" : String(raw).trim();
      if (text === "") {
        // Include null so PATCH can clear an optional JSON column. Omit
        // would leave the previous value (applyWrite is key-present).
        body[field.name] = null;
        continue;
      }
      try {
        body[field.name] = JSON.parse(text) as unknown;
      } catch {
        jsonErrors[field.name] = "must be valid JSON";
      }
      continue;
    }
    if (field.type === "boolean") {
      body[field.name] = Boolean(raw);
      continue;
    }
    const constraint = constraintError(field, raw);
    if (constraint) {
      jsonErrors[field.name] = constraint;
      continue;
    }
    if (field.type === "decimal") {
      // Decimals are submitted as an exact string, never a JSON number: a JSON
      // body decodes numbers to float64 on the server, which cannot represent a
      // decimal exactly (the data plane rejects a float for a decimal column).
      if (isEmptyFormValue(raw)) {
        body[field.name] = null;
        continue;
      }
      const text = String(raw).trim();
      if (!/^-?\d+(\.\d+)?$/.test(text)) {
        jsonErrors[field.name] = "must be a decimal";
        continue;
      }
      body[field.name] = text;
      continue;
    }
    if (field.type === "integer" || field.type === "float") {
      if (isEmptyFormValue(raw)) {
        body[field.name] = null;
        continue;
      }
      const n = Number(raw);
      if (Number.isNaN(n)) {
        jsonErrors[field.name] = "must be a number";
        continue;
      }
      // An integer past 2^53 has no exact JSON number: send its digits, which
      // the server reads exactly (issue #454).
      const digits = String(raw).trim();
      if (field.type === "integer" && /^-?\d+$/.test(digits) && !Number.isSafeInteger(n)) {
        body[field.name] = digits;
        continue;
      }
      body[field.name] = field.type === "integer" ? Math.trunc(n) : n;
      continue;
    }
    if (isEmptyFormValue(raw)) {
      body[field.name] = null;
      continue;
    }
    if (field.type === "datetime") {
      body[field.name] = datetimeLocalToRFC3339(String(raw));
      continue;
    }
    if (field.type === "date") {
      // ADMIN-1 asDate expects YYYY-MM-DD; datetime-local is out of band here.
      body[field.name] = String(raw).trim().slice(0, 10);
      continue;
    }
    if (field.type === "time") {
      body[field.name] = padClock(String(raw).trim());
      continue;
    }
    body[field.name] = raw;
  }
  return { body, jsonErrors };
}

// padClock turns an HTML time value HH:MM into HH:MM:SS. The request format
// is the full clock.
function padClock(value: string): string {
  return value.length === 5 ? `${value}:00` : value;
}

// formPattern is the pattern compiled with the u flag. `.` outside a class is
// `[^\n]`, matching RE2: one code point, every character except newline.
export function formPattern(pattern: string): string {
  let out = "";
  let inClass = false;
  for (let i = 0; i < pattern.length; i++) {
    const c = pattern[i];
    if (c === "\\") {
      out += c;
      if (i + 1 < pattern.length) {
        i++;
        out += pattern[i];
      }
      continue;
    }
    if (c === "[") {
      inClass = true;
    } else if (inClass && c === "]") {
      inClass = false;
    }
    if (c === "." && !inClass) {
      out += "[^\\n]";
      continue;
    }
    out += c;
  }
  return out;
}

function constraintError(field: FieldMeta, raw: unknown): string {
  if (isEmptyFormValue(raw)) {
    return "";
  }
  if (field.max_length && [...String(raw)].length > field.max_length) {
    return "is too long";
  }
  if (field.pattern && !new RegExp(formPattern(field.pattern), "u").test(String(raw))) {
    return "does not match pattern";
  }
  if ((field.minimum || field.maximum) && (field.type === "integer" || field.type === "float")) {
    const n = Number(raw);
    if (Number.isNaN(n)) {
      return "must be a number";
    }
    if (field.minimum !== undefined && field.minimum !== "" && n < Number(field.minimum)) {
      return `must be at least ${field.minimum}`;
    }
    if (field.maximum !== undefined && field.maximum !== "" && n > Number(field.maximum)) {
      return `must be at most ${field.maximum}`;
    }
  }
  if ((field.minimum || field.maximum) && field.type === "decimal") {
    const text = String(raw).trim();
    if (!/^-?\d+(\.\d+)?$/.test(text)) {
      return "must be a decimal";
    }
    if (field.minimum && compareDecimal(text, field.minimum) < 0) {
      return `must be at least ${field.minimum}`;
    }
    if (field.maximum && compareDecimal(text, field.maximum) > 0) {
      return `must be at most ${field.maximum}`;
    }
  }
  return "";
}

/** compareDecimal reports the magnitude order of two decimal strings. */
export function compareDecimal(a: string, b: string): number {
  const norm = (raw: string) => {
    let t = raw.trim();
    let neg = false;
    if (t.startsWith("-")) {
      neg = true;
      t = t.slice(1);
    }
    const parts = t.split(".");
    const ip = (parts[0] || "0").replace(/^0+(?=\d)/, "");
    const fp = (parts[1] || "").replace(/0+$/, "");
    if (ip === "0" && fp === "") neg = false;
    return { neg, ip, fp };
  };
  const left = norm(a);
  const right = norm(b);
  if (left.neg !== right.neg) {
    return left.neg ? -1 : 1;
  }
  const sign = left.neg ? -1 : 1;
  if (left.ip.length !== right.ip.length) {
    return sign * (left.ip.length < right.ip.length ? -1 : 1);
  }
  if (left.ip !== right.ip) {
    return sign * (left.ip < right.ip ? -1 : 1);
  }
  if (left.fp !== right.fp) {
    return sign * (left.fp < right.fp ? -1 : 1);
  }
  return 0;
}

function isEmptyFormValue(raw: unknown): boolean {
  return raw === "" || raw === undefined || raw === null;
}

/**
 * Convert a `datetime-local` value to RFC3339 for ADMIN-1 `asDateTime`.
 *
 * `<input type="datetime-local">` submits `YYYY-MM-DDTHH:mm` (optional
 * seconds, no offset). The Go converter only accepts RFC3339 / RFC3339Nano.
 * Wall time is treated as the browser's local zone; the result is ISO-8601
 * with a `Z` offset (`Date.toISOString()`). Values that already carry `Z`
 * or a numeric offset are left unchanged. Date-only fields stay YYYY-MM-DD
 * in `formValuesToBody` and never go through this helper.
 *
 * Examples:
 *   `2026-08-18T12:30`     → `2026-08-18T...Z` (local → UTC)
 *   `2026-08-18T12:30:00Z` → unchanged
 */
export function datetimeLocalToRFC3339(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed === "") {
    return trimmed;
  }
  if (/[Zz]$/.test(trimmed) || /[+-]\d{2}:\d{2}$/.test(trimmed)) {
    return trimmed;
  }
  const match = trimmed.match(
    /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?$/,
  );
  if (match) {
    const year = Number(match[1]);
    const month = Number(match[2]);
    const day = Number(match[3]);
    const hour = Number(match[4]);
    const minute = Number(match[5]);
    const second = match[6] ? Number(match[6]) : 0;
    const millis = match[7] ? Number(match[7].slice(0, 3).padEnd(3, "0")) : 0;
    const date = new Date(year, month - 1, day, hour, minute, second, millis);
    if (!Number.isNaN(date.getTime())) {
      return date.toISOString();
    }
    const ss = String(second).padStart(2, "0");
    return `${match[1]}-${match[2]}-${match[3]}T${match[4]}:${match[5]}:${ss}Z`;
  }
  const parsed = new Date(trimmed);
  if (!Number.isNaN(parsed.getTime())) {
    return parsed.toISOString();
  }
  const withSeconds = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(trimmed) ? `${trimmed}:00` : trimmed;
  return withSeconds.endsWith("Z") ? withSeconds : `${withSeconds}Z`;
}

function valueToForm(field: FieldMeta, raw: unknown): unknown {
  if (field.type === "boolean") {
    if (field.writeonly) {
      return null;
    }
    return Boolean(raw);
  }
  if (isManyToMany(field) || isHasMany(field)) {
    return toIdList(raw);
  }
  if (isFileField(field)) {
    return asFileValue(raw);
  }
  if (field.type === "json") {
    if (raw === undefined || raw === null) {
      return "";
    }
    // The JSON text, which formValuesToBody parses: a string has its quotes
    // (#697), an empty one included.
    try {
      return JSON.stringify(raw, null, 2);
    } catch {
      return String(raw);
    }
  }
  if (field.type === "datetime" && typeof raw === "string") {
    return datetimeLocalValue(raw);
  }
  if (field.type === "date" && typeof raw === "string") {
    return raw.slice(0, 10);
  }
  if (raw === undefined || raw === null) {
    return emptyFormValue(field);
  }
  return raw;
}

function datetimeLocalValue(raw: string): string {
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) {
    return raw.length >= 16 ? raw.slice(0, 16) : raw;
  }
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}
