import { describe, expect, it } from "vitest";

import type { FieldMeta } from "./api/types";
import { changedFieldNames, compareDecimal, editBody, emptyFormValue, formPattern, formValuesToBody, formatCell, relationListQuery, relationOptions, rowToFormValues, toIdList, toRelId } from "./fields";

function field(partial: Pick<FieldMeta, "name" | "type"> & Partial<FieldMeta>): FieldMeta {
  return {
    required: false,
    readonly: false,
    ...partial,
  };
}

describe("formValuesToBody", () => {
  it("includes emptied optional string/text/date/datetime/json as null", () => {
    const fields: FieldMeta[] = [
      field({ name: "note", type: "string" }),
      field({ name: "body", type: "text" }),
      field({ name: "due", type: "date" }),
      field({ name: "published_at", type: "datetime" }),
      field({ name: "payload", type: "json" }),
    ];
    const { body, jsonErrors } = formValuesToBody(
      { note: "", body: null, due: undefined, published_at: "", payload: "  " },
      fields,
    );
    expect(jsonErrors).toEqual({});
    expect(body).toEqual({
      note: null,
      body: null,
      due: null,
      published_at: null,
      payload: null,
    });
  });

  it("includes required empties as null so the server can 422", () => {
    const fields: FieldMeta[] = [field({ name: "name", type: "string", required: true })];
    const { body, jsonErrors } = formValuesToBody({ name: "" }, fields);
    expect(jsonErrors).toEqual({});
    expect(body).toEqual({ name: null });
  });

  it("sends null for emptied optional numbers and keeps 0", () => {
    const fields: FieldMeta[] = [
      field({ name: "price", type: "integer" }),
      field({ name: "weight", type: "float" }),
      field({ name: "qty", type: "decimal" }),
    ];
    const cleared = formValuesToBody({ price: "", weight: null, qty: undefined }, fields);
    expect(cleared.jsonErrors).toEqual({});
    expect(cleared.body).toEqual({ price: null, weight: null, qty: null });

    // integer/float stay JSON numbers; decimal is an exact string (never a
    // float, which the data plane rejects for a decimal column).
    const zeros = formValuesToBody({ price: 0, weight: "0", qty: 0 }, fields);
    expect(zeros.jsonErrors).toEqual({});
    expect(zeros.body).toEqual({ price: 0, weight: 0, qty: "0" });
  });

  it("sends decimal as an exact string and rejects non-numeric text", () => {
    const fields: FieldMeta[] = [field({ name: "amount", type: "decimal" })];
    const ok = formValuesToBody({ amount: "19.9999" }, fields);
    expect(ok.jsonErrors).toEqual({});
    expect(ok.body).toEqual({ amount: "19.9999" });

    const bad = formValuesToBody({ amount: "1.2.3" }, fields);
    expect(bad.jsonErrors).toHaveProperty("amount");
  });

  it("always sends booleans, including false", () => {
    const fields: FieldMeta[] = [field({ name: "active", type: "boolean" })];
    const { body, jsonErrors } = formValuesToBody({ active: false }, fields);
    expect(jsonErrors).toEqual({});
    expect(body).toEqual({ active: false });
  });

  it("keeps invalid JSON as jsonErrors and omits that key", () => {
    const fields: FieldMeta[] = [
      field({ name: "payload", type: "json" }),
      field({ name: "note", type: "string" }),
    ];
    const { body, jsonErrors } = formValuesToBody({ payload: "{", note: "" }, fields);
    expect(jsonErrors).toEqual({ payload: "must be valid JSON" });
    expect(body).toEqual({ note: null });
    expect(body).not.toHaveProperty("payload");
  });

  it("starts from a declared default and still submits an explicit zero", () => {
    const fields: FieldMeta[] = [
      field({ name: "count", type: "integer", default: "1", minimum: "0" }),
      field({ name: "active", type: "boolean", default: "true" }),
      field({ name: "status", type: "string", default: "draft" }),
      field({ name: "note", type: "text", pattern: "^[a-z]+$" }),
    ];
    expect(emptyFormValue(fields[0])).toBe(1);
    expect(emptyFormValue(fields[1])).toBe(true);
    expect(emptyFormValue(fields[2])).toBe("draft");

    const explicit = formValuesToBody({ count: 0, active: false, status: "published", note: "hello" }, fields);
    expect(explicit.jsonErrors).toEqual({});
    expect(explicit.body).toEqual({ count: 0, active: false, status: "published", note: "hello" });

    const bad = formValuesToBody({ count: 0, active: false, status: "published", note: "Hello" }, fields);
    expect(bad.jsonErrors).toEqual({ note: "does not match pattern" });
  });

  it("matches one code point for dot, the same set as the request", () => {
    expect(formPattern(".")).toBe("[^\\n]");
    expect(formPattern("\\.")).toBe("\\.");
    expect(formPattern("[.]")).toBe("[.]");
    const one = new RegExp(formPattern("^.$"), "u");
    expect(one.test("😀")).toBe(true);
    expect(one.test("\r")).toBe(true);
    expect(one.test("\n")).toBe(false);
    expect(new RegExp(formPattern("^.{2}$"), "u").test("😀")).toBe(false);
    const fields: FieldMeta[] = [field({ name: "note", type: "text", pattern: "^.$" })];
    expect(formValuesToBody({ note: "😀" }, fields).jsonErrors).toEqual({});
    expect(formValuesToBody({ note: "\n" }, fields).jsonErrors).toEqual({ note: "does not match pattern" });
  });

  it("counts max_length in code points and treats -0 as zero", () => {
    const fields: FieldMeta[] = [field({ name: "name", type: "string", max_length: 1 })];
    expect(formValuesToBody({ name: "é" }, fields).jsonErrors).toEqual({});
    expect(formValuesToBody({ name: "👍" }, fields).jsonErrors).toEqual({});
    expect(formValuesToBody({ name: "éé" }, fields).jsonErrors).toEqual({ name: "is too long" });
    expect(compareDecimal("0", "-0")).toBe(0);
    expect(compareDecimal("-0.0", "0.00")).toBe(0);
  });

  it("does not put readonly fields in the body", () => {
    const fields: FieldMeta[] = [
      field({ name: "id", type: "integer", readonly: true }),
      field({ name: "note", type: "text" }),
    ];
    const { body } = formValuesToBody({ id: 3, note: "" }, fields);
    expect(body).toEqual({ note: null });
  });

  it("leaves a blank write-only field out of an update", () => {
    const fields: FieldMeta[] = [
      field({ name: "password", type: "string", required: true, writeonly: true }),
      field({ name: "active", type: "boolean", writeonly: true }),
      field({ name: "note", type: "text" }),
    ];
    expect(emptyFormValue(fields[1])).toBeNull();
    const { body } = formValuesToBody({ password: "", active: null, note: "hi" }, fields);
    expect(body).toEqual({ note: "hi" });
    expect(formValuesToBody({ password: "", active: false, note: "hi" }, fields).body).toEqual({
      active: false,
      note: "hi",
    });
    expect(formValuesToBody({ password: "s3cret", active: true, note: "hi" }, fields).body).toEqual({
      password: "s3cret",
      active: true,
      note: "hi",
    });
  });
});

describe("relationListQuery", () => {
  it("sends search only when the related model is searchable", () => {
    expect(relationListQuery(true, "north", 100)).toEqual({ per_page: 100, search: "north" });
    // not searchable → no search param (it would be a no-op that hides rows)
    expect(relationListQuery(false, "north", 100)).toEqual({ per_page: 100 });
    // empty term → no search param
    expect(relationListQuery(true, "", 100)).toEqual({ per_page: 100 });
  });
});

describe("relationOptions (picker options)", () => {
  const rows = [
    { id: 1, title: "North" },
    { id: 2, title: "South" },
  ];

  it("labels rows by the label_field JSON key", () => {
    expect(relationOptions(rows, "id", "title")).toEqual([
      { value: "1", label: "North" },
      { value: "2", label: "South" },
    ]);
  });

  it("falls back to the primary key when the label field is not a row key", () => {
    // label_field must be a field name (json key), not a SQL column: a mismatch
    // falls back to the pk instead of crashing.
    expect(relationOptions(rows, "id", "name")).toEqual([
      { value: "1", label: "1" },
      { value: "2", label: "2" },
    ]);
  });

  it("supports uuid / string primary keys", () => {
    const uuidRows = [{ uid: "6f9619ff-8b86", title: "North" }];
    expect(relationOptions(uuidRows, "uid", "title")).toEqual([
      { value: "6f9619ff-8b86", label: "North" },
    ]);
  });
});

describe("belongs_to fields", () => {
  const rel = (): FieldMeta => ({
    name: "warehouse_id",
    type: "relation",
    required: false,
    readonly: false,
    related: { slug: "warehouses", kind: "belongs_to", label_field: "name" },
  });

  it("sends the selected foreign key as given (the server coerces it to the key type)", () => {
    const { body } = formValuesToBody({ warehouse_id: "7" }, [rel()]);
    expect(body.warehouse_id).toBe("7");
    expect(formValuesToBody({ warehouse_id: "007" }, [rel()]).body.warehouse_id).toBe("007");
    expect(formValuesToBody({ warehouse_id: 7 }, [rel()]).body.warehouse_id).toBe(7);
  });

  it("keeps a uuid / string foreign key as a string", () => {
    const uuid = "6f9619ff-8b86-d011-b42d-00c04fc964ff";
    const { body } = formValuesToBody({ warehouse_id: uuid }, [rel()]);
    expect(body.warehouse_id).toBe(uuid);
  });

  it("sends null to clear an optional belongs_to", () => {
    const { body } = formValuesToBody({ warehouse_id: "" }, [rel()]);
    expect(body.warehouse_id).toBeNull();
  });

  it("submits a one_to_one id the same way as belongs_to", () => {
    const field = rel();
    field.related = { slug: "profiles", kind: "one_to_one", label_field: "name" };
    const { body } = formValuesToBody({ warehouse_id: "7" }, [field]);
    expect(body.warehouse_id).toBe("7");
    const cleared = formValuesToBody({ warehouse_id: "" }, [field]);
    expect(cleared.body.warehouse_id).toBeNull();
  });
});

describe("many_to_many fields", () => {
  const rel = (): FieldMeta => ({
    name: "warehouses",
    type: "relation",
    required: false,
    readonly: false,
    related: { slug: "warehouses", kind: "many_to_many", label_field: "name" },
  });

  it("submits the selected ids as given", () => {
    const { body } = formValuesToBody({ warehouses: ["1", "2", "3"] }, [rel()]);
    expect(body.warehouses).toEqual(["1", "2", "3"]);
  });

  it("submits an empty list to clear the relation", () => {
    const { body } = formValuesToBody({ warehouses: [] }, [rel()]);
    expect(body.warehouses).toEqual([]);
  });

  it("preserves string / uuid ids instead of dropping them", () => {
    const uuid = "6f9619ff-8b86-d011-b42d-00c04fc964ff";
    const { body } = formValuesToBody({ warehouses: [uuid, "abc"] }, [rel()]);
    expect(body.warehouses).toEqual([uuid, "abc"]);
  });

  it("drops only null / undefined / empty entries", () => {
    const { body } = formValuesToBody({ warehouses: ["4", "", null, 5] }, [rel()]);
    expect(body.warehouses).toEqual(["4", 5]);
  });
});

describe("clock and enum labels", () => {
  it("pads a short clock and shows the enum label", () => {
    const fields: FieldMeta[] = [
      field({ name: "opens", type: "time" }),
      field({
        name: "status",
        type: "string",
        choices: [
          { value: "draft", label: "Draft" },
          { value: "published", label: "Published" },
        ],
      }),
    ];
    const { body } = formValuesToBody({ opens: "09:05", status: "draft" }, fields);
    expect(body.opens).toBe("09:05:00");
    expect(formatCell("draft", fields[1])).toBe("Draft (draft)");
    expect(formatCell("published", fields[1])).toBe("Published (published)");
  });
});

describe("edit round trip (issue #454)", () => {
  const f = (name: string, type: string): FieldMeta =>
    ({ name, type, required: false, readonly: false }) as FieldMeta;
  const fields = [f("name", "string"), f("published_at", "datetime"), f("big", "integer")];
  const row = JSON.parse('{"name":"x","published_at":"2026-08-18T12:30:45.123456Z","big":9007199254740993}');

  it("sends only what the edit changed", () => {
    const loaded = rowToFormValues(row, fields);
    const values = { ...loaded, name: "renamed" };
    const only = changedFieldNames(values, loaded, fields);
    expect([...only]).toEqual(["name"]);
    const { body } = formValuesToBody(values, fields, only);
    // The datetime (minute precision in the form) and the integer (rounded
    // by JSON.parse) are not written back.
    expect(body).toEqual({ name: "renamed" });
  });

  it("shows a JSON string with its quotes and saves it as a string", () => {
    const doc = [f("doc", "json")];
    for (const stored of ['"hello"', '"42"', '"{\\"a\\":1}"', '""', '"null"', "42", "true", '{"a":1}', "[1]"]) {
      const value = JSON.parse(stored) as unknown;
      const loaded = rowToFormValues({ doc: value }, doc);
      expect(JSON.parse(String(loaded.doc))).toEqual(value);
      const { body, jsonErrors } = editBody({ doc: `${String(loaded.doc)} ` }, loaded, { fields: doc });
      expect(jsonErrors).toEqual({});
      expect(body).toEqual({ doc: value });
    }
    expect(rowToFormValues({ doc: null }, doc)).toEqual({ doc: "" });
  });

  it("sends nothing for an unchanged save", () => {
    const loaded = rowToFormValues(row, fields);
    const only = changedFieldNames({ ...loaded }, loaded, fields);
    expect(formValuesToBody({ ...loaded }, fields, only).body).toEqual({});
  });

  it("does not send a number typed back to the loaded value", () => {
    const loaded = rowToFormValues(row, fields);
    // The number input holds strings; past 2^53 the loaded value is rounded.
    const values = { ...loaded, big: String(loaded.big) };
    expect([...changedFieldNames(values, loaded, fields)]).toEqual([]);
    expect([...changedFieldNames({ ...loaded, big: "1" }, loaded, fields)]).toEqual(["big"]);
  });

  it("sends a big integer whose float rounds onto the loaded one", () => {
    // Stored 9007199254740995 loads as ...996; typing ...997 (which Number()
    // also reads as ...996) is a change, sent as its digits.
    const big = [f("big", "integer")];
    const loaded = rowToFormValues(JSON.parse('{"big":9007199254740995}'), big);
    const values = { big: "9007199254740997" };
    expect([...changedFieldNames(values, loaded, big)]).toEqual(["big"]);
    expect(editBody(values, loaded, { fields: big }).body).toEqual({ big: "9007199254740997" });
    expect(editBody({ big: "9007199254740996" }, loaded, { fields: big }).body).toEqual({});
  });

  it("always sends the loaded version, even a read-only one", () => {
    const versioned = [f("title", "string"), { ...f("version", "integer"), readonly: true } as FieldMeta];
    const loaded = rowToFormValues({ title: "a", version: 3 }, versioned);
    const { body } = editBody({ ...loaded, title: "b" }, loaded, { fields: versioned, version: "version" });
    expect(body).toEqual({ title: "b", version: 3 });
    // An unchanged save still carries the guard.
    expect(editBody({ ...loaded }, loaded, { fields: versioned, version: "version" }).body).toEqual({ version: 3 });
  });

  it("keeps the loaded version when no field lists it (issue #696)", () => {
    // meta advertises the guard, but Options.Fields omits the column: the
    // loaded row still has to carry it into the edit body, or the PATCH goes
    // out version-less and a stale edit wins.
    const balance = [f("balance", "integer")];
    const loaded = rowToFormValues({ balance: 100, version: 1 }, balance, "version");
    expect(loaded).toEqual({ balance: 100, version: 1 });
    const { body } = editBody({ ...loaded, balance: 110 }, loaded, { fields: balance, version: "version" });
    expect(body).toEqual({ balance: 110, version: 1 });
    // An unchanged save still carries the guard.
    expect(editBody({ ...loaded }, loaded, { fields: balance, version: "version" }).body).toEqual({ version: 1 });
    // A row without the key (a create response, a model without the column)
    // adds nothing.
    expect(rowToFormValues({ balance: 100 }, balance, "version")).toEqual({ balance: 100 });
  });

  it("treats a re-picked relation key as no change (issue #452 keeps the picker's strings)", () => {
    // An integer-keyed belongs_to and many_to_many load as numbers; the
    // picker emits the string ids of the same keys. That is no change, nor
    // is a reordered or removed-and-re-added tag.
    const rel = (name: string, kind: string) =>
      ({ ...f(name, "relation"), related: { kind, slug: "x", label_field: "name" } }) as unknown as FieldMeta;
    const relFields = [f("name", "string"), rel("author_id", "belongs_to"), rel("tags", "many_to_many")];
    const loaded = rowToFormValues({ name: "x", author_id: 5, tags: [1, 2] }, relFields);
    expect([...changedFieldNames({ ...loaded, author_id: "5", tags: ["1", "2"] }, loaded, relFields)]).toEqual([]);
    expect([...changedFieldNames({ ...loaded, tags: ["2", "1"] }, loaded, relFields)]).toEqual([]);
    expect(editBody({ ...loaded, author_id: "5", tags: ["1", "2"] }, loaded, { fields: relFields }).body).toEqual({});
    // A different key, or a different set, is a change.
    expect([...changedFieldNames({ ...loaded, author_id: "6", tags: ["1", "2", "3"] }, loaded, relFields)].sort()).toEqual(["author_id", "tags"]);
    // Clearing a relation is a change; two empties are not.
    expect([...changedFieldNames({ ...loaded, author_id: "" }, loaded, relFields)]).toEqual(["author_id"]);
    const none = rowToFormValues({ name: "x", author_id: null, tags: [] }, relFields);
    expect([...changedFieldNames({ ...none, author_id: "", tags: [] }, none, relFields)]).toEqual([]);
  });

  it("sends an integer past 2^53 as its digits", () => {
    const { body } = formValuesToBody({ big: "9007199254740993" }, [f("big", "integer")]);
    expect(body.big).toBe("9007199254740993");
    expect(formValuesToBody({ big: "42" }, [f("big", "integer")]).body.big).toBe(42);
  });

  it("sends every field on create (no only set)", () => {
    const { body } = formValuesToBody({ name: "a", published_at: "", big: "" }, fields);
    expect(Object.keys(body).sort()).toEqual(["big", "name", "published_at"]);
  });
});

describe("relation ids (issue #452)", () => {
  it("keeps a string key byte for byte", () => {
    expect(toRelId("007")).toBe("007");
    expect(toRelId("123")).toBe("123");
    expect(toRelId("1e3")).toBe("1e3");
    expect(toRelId("0x10")).toBe("0x10");
    expect(toRelId("Infinity")).toBe("Infinity");
    expect(toRelId(" US ")).toBe("US");
  });
  it("keeps a number a number", () => {
    expect(toRelId(5)).toBe(5);
  });
  it("keeps many_to_many ids as given", () => {
    expect(toIdList(["007", 5, "", null, "a-b"])).toEqual(["007", 5, "a-b"]);
    expect(toIdList("nope")).toEqual([]);
  });
});
