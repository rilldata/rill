import { describe, expect, it } from "vitest";
import { getTableNameFromFromClause } from "./model-editor-utils";

const schema = {
  my_table: ["a", "b"],
  "My Table": ["c"],
  OtherTable: ["d"],
};

describe("getTableNameFromFromClause", () => {
  it("returns undefined for empty sql or schema", () => {
    expect(getTableNameFromFromClause("", schema)).toBeUndefined();
    expect(getTableNameFromFromClause("SELECT 1", {})).toBeUndefined();
    expect(getTableNameFromFromClause("SELECT * FROM my_table", {})).toBe(
      undefined,
    );
  });

  it("finds an unquoted table name case-insensitively", () => {
    expect(getTableNameFromFromClause("select * from MY_TABLE", schema)).toBe(
      "my_table",
    );
    expect(getTableNameFromFromClause("SELECT *\nFROM\nmy_table", schema)).toBe(
      "my_table",
    );
  });

  it("finds a double-quoted table name", () => {
    expect(getTableNameFromFromClause('SELECT * FROM "my_table"', schema)).toBe(
      "my_table",
    );
    expect(getTableNameFromFromClause('SELECT * FROM "MY_TABLE"', schema)).toBe(
      "my_table",
    );
  });

  it("finds a double-quoted table name containing spaces", () => {
    expect(getTableNameFromFromClause('SELECT * FROM "My Table"', schema)).toBe(
      "My Table",
    );
  });

  it("finds a backtick-quoted table name", () => {
    expect(getTableNameFromFromClause("SELECT * FROM `my_table`", schema)).toBe(
      "my_table",
    );
  });

  it("finds a bracket-quoted table name", () => {
    expect(getTableNameFromFromClause("SELECT * FROM [my_table]", schema)).toBe(
      "my_table",
    );
  });

  it("unescapes doubled double-quotes inside a quoted table name", () => {
    const quotedSchema = {
      Sales: ["a"],
      'Sales"2026': ["b"],
    };
    expect(
      getTableNameFromFromClause('SELECT * FROM "Sales""2026"', quotedSchema),
    ).toBe('Sales"2026');
    expect(
      getTableNameFromFromClause('SELECT * FROM "Sales"', quotedSchema),
    ).toBe("Sales");
  });

  it("unescapes doubled backticks and brackets inside a quoted table name", () => {
    const quotedSchema = {
      "Sales`2026": ["a"],
      "Sales]2026": ["b"],
    };
    expect(
      getTableNameFromFromClause("SELECT * FROM `Sales``2026`", quotedSchema),
    ).toBe("Sales`2026");
    expect(
      getTableNameFromFromClause("SELECT * FROM [Sales]]2026]", quotedSchema),
    ).toBe("Sales]2026");
  });

  it("finds the table name in a parenthesized SELECT", () => {
    expect(
      getTableNameFromFromClause('(SELECT * FROM "my_table")', schema),
    ).toBe("my_table");
    expect(getTableNameFromFromClause("(SELECT * FROM my_table)", schema)).toBe(
      "my_table",
    );
    expect(
      getTableNameFromFromClause("((SELECT * FROM `my_table`))", schema),
    ).toBe("my_table");
    expect(
      getTableNameFromFromClause("(SELECT * FROM [My Table])", schema),
    ).toBe("My Table");
    expect(
      getTableNameFromFromClause(
        '(SELECT EXTRACT(YEAR FROM "timestamp") FROM "my_table")',
        schema,
      ),
    ).toBe("my_table");
  });

  it("prefers the outermost SELECT's FROM over a scalar subquery", () => {
    const subquerySchema = {
      payments: ["payment_amount"],
      orders: ["order_id"],
    };
    expect(
      getTableNameFromFromClause(
        'SELECT (SELECT SUM(payment_amount) FROM payments) AS total, order_id FROM "orders"',
        subquerySchema,
      ),
    ).toBe("orders");
  });

  it("ignores FROM inside expressions, comments, and string literals", () => {
    expect(
      getTableNameFromFromClause(
        'SELECT EXTRACT(YEAR FROM "timestamp") FROM my_table',
        schema,
      ),
    ).toBe("my_table");
    expect(
      getTableNameFromFromClause(
        '-- Read FROM "archive"\nSELECT * FROM my_table',
        schema,
      ),
    ).toBe("my_table");
    expect(
      getTableNameFromFromClause(
        '/* FROM "archive" */ SELECT * FROM my_table',
        schema,
      ),
    ).toBe("my_table");
    expect(
      getTableNameFromFromClause(
        "SELECT 'FROM \"archive\"' AS label FROM my_table",
        schema,
      ),
    ).toBe("my_table");
  });

  it("returns undefined when the table is not in the schema", () => {
    expect(
      getTableNameFromFromClause('SELECT * FROM "unknown_table"', schema),
    ).toBeUndefined();
    expect(
      getTableNameFromFromClause("SELECT * FROM unknown_table", schema),
    ).toBeUndefined();
  });
});
