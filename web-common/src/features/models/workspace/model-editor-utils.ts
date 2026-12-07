function skipWhitespaceAndComments(sql: string, startIdx: number): number {
  let i = startIdx;
  const len = sql.length;

  while (i < len) {
    const ch = sql[i];
    if (/\s/.test(ch)) {
      i++;
      continue;
    }
    if (ch === "-" && sql[i + 1] === "-") {
      i += 2;
      while (i < len && sql[i] !== "\n") i++;
      continue;
    }
    if (ch === "/" && sql[i + 1] === "*") {
      i += 2;
      while (i < len && !(sql[i] === "*" && sql[i + 1] === "/")) i++;
      i += 2;
      continue;
    }
    break;
  }

  return i;
}

// Reads a quoted identifier starting at startIdx, which must point at a
// double quote, backtick, or opening bracket. Returns the decoded value
// (doubled delimiters unescaped to a single delimiter) and the index just
// past the closing delimiter, or undefined if the identifier is unterminated.
function readQuotedIdentifier(
  sql: string,
  startIdx: number,
): { value: string; endIndex: number } | undefined {
  const len = sql.length;
  const open = sql[startIdx];
  if (open !== '"' && open !== "`" && open !== "[") return undefined;

  const close = open === "[" ? "]" : open;
  let i = startIdx + 1;
  let out = "";
  while (i < len) {
    if (sql[i] === close) {
      if (sql[i + 1] === close) {
        out += close;
        i += 2;
      } else {
        return { value: out, endIndex: i + 1 };
      }
    } else {
      out += sql[i];
      i++;
    }
  }
  return undefined;
}

function readNextIdentifier(sql: string, startIdx: number): string | undefined {
  const i = skipWhitespaceAndComments(sql, startIdx);
  const len = sql.length;
  if (i >= len) return undefined;

  const quoted = readQuotedIdentifier(sql, i);
  if (quoted) return quoted.value || undefined;

  const ch = sql[i];
  if (/[A-Za-z0-9_]/.test(ch)) {
    const start = i;
    let end = i;
    while (end < len && /[A-Za-z0-9_]/.test(sql[end])) end++;
    return sql.slice(start, end);
  }

  return undefined;
}

export function getTableNameFromFromClause(
  sql: string,
  schema: { [table: string]: string[] },
): string | undefined {
  if (!sql || !schema) return undefined;

  // One entry per open parenthesis (plus the top level at index 0): whether a
  // SELECT has been seen at that level. A FROM only belongs to a SELECT scope
  // when its own parenthesis level has seen a SELECT, so the FROM inside a
  // function call such as EXTRACT(YEAR FROM ...) is skipped while the FROM in
  // a parenthesized SELECT such as (SELECT * FROM t) is matched.
  const selectScopes = [false];
  // First FROM table name (or undefined when no identifier follows) per
  // parenthesis depth. Resolved after the scan so the shallowest depth
  // wins; see the outermost-depth selection below.
  const tableNameByDepth = new Map<number, string | undefined>();
  let prevKeyword = "";
  let i = 0;
  const len = sql.length;

  while (i < len) {
    i = skipWhitespaceAndComments(sql, i);
    if (i >= len) break;

    const ch = sql[i];

    // Single-quoted string literal (handles '' escapes)
    if (ch === "'") {
      i++;
      while (i < len) {
        if (sql[i] === "'" && sql[i + 1] === "'") {
          i += 2;
        } else if (sql[i] === "'") {
          i++;
          break;
        } else {
          i++;
        }
      }
      prevKeyword = "";
      continue;
    }

    if (ch === "(") {
      selectScopes.push(false);
      prevKeyword = "";
      i++;
      continue;
    }

    if (ch === ")") {
      if (selectScopes.length > 1) selectScopes.pop();
      prevKeyword = "";
      i++;
      continue;
    }

    // Quoted identifiers: "...", `...`, [...]
    if (ch === '"' || ch === "`" || ch === "[") {
      const scanned = readQuotedIdentifier(sql, i);
      i = scanned ? scanned.endIndex : len;
      prevKeyword = "";
      continue;
    }

    if (/[A-Za-z0-9_]/.test(ch)) {
      const start = i;
      while (i < len && /[A-Za-z0-9_]/.test(sql[i])) i++;
      const word = sql.slice(start, i).toUpperCase();

      if (word === "SELECT") {
        selectScopes[selectScopes.length - 1] = true;
      }

      if (
        word === "FROM" &&
        selectScopes[selectScopes.length - 1] &&
        prevKeyword !== "DISTINCT"
      ) {
        const depth = selectScopes.length - 1;
        if (!tableNameByDepth.has(depth)) {
          tableNameByDepth.set(depth, readNextIdentifier(sql, i));
        }
      }

      prevKeyword = word;
      continue;
    }

    prevKeyword = "";
    i++;
  }

  if (tableNameByDepth.size === 0) return undefined;

  // Prefer the outermost SELECT's FROM: a scalar subquery in the select
  // list is scanned before the outer FROM, so its table is only used when
  // no shallower FROM exists (e.g. the whole statement is parenthesized).
  const outermostDepth = Math.min(...tableNameByDepth.keys());
  const tableName = tableNameByDepth.get(outermostDepth);
  if (!tableName) return undefined;

  const upperTarget = tableName.toUpperCase();
  return Object.keys(schema).find(
    (schemaTableName) => schemaTableName.toUpperCase() === upperTarget,
  );
}
