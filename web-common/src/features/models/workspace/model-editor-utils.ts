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

function readNextIdentifier(sql: string, startIdx: number): string | undefined {
  let i = skipWhitespaceAndComments(sql, startIdx);
  const len = sql.length;
  if (i >= len) return undefined;

  const ch = sql[i];
  if (ch === '"' || ch === "`") {
    const quote = ch;
    i++;
    let out = "";
    while (i < len) {
      if (sql[i] === quote) {
        if (sql[i + 1] === quote) {
          out += quote;
          i += 2;
        } else {
          return out || undefined;
        }
      } else {
        out += sql[i];
        i++;
      }
    }
    return undefined;
  }

  if (ch === "[") {
    const closeIdx = sql.indexOf("]", i + 1);
    if (closeIdx === -1) return undefined;
    const out = sql.slice(i + 1, closeIdx);
    return out || undefined;
  }

  if (/[A-Za-z0-9_]/.test(ch)) {
    const start = i;
    while (i < len && /[A-Za-z0-9_]/.test(sql[i])) i++;
    return sql.slice(start, i);
  }

  return undefined;
}

export function getTableNameFromFromClause(
  sql: string,
  schema: { [table: string]: string[] },
): string | undefined {
  if (!sql || !schema) return undefined;

  let parenDepth = 0;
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
      parenDepth++;
      prevKeyword = "";
      i++;
      continue;
    }

    if (ch === ")") {
      if (parenDepth > 0) parenDepth--;
      prevKeyword = "";
      i++;
      continue;
    }

    // Quoted identifiers: "...", `...`, [...]
    if (ch === '"' || ch === "`" || ch === "[") {
      const endChar = ch === "[" ? "]" : ch;
      i++;
      while (i < len) {
        if (sql[i] === endChar) {
          if ((ch === '"' || ch === "`") && sql[i + 1] === endChar) {
            i += 2;
          } else {
            i++;
            break;
          }
        } else {
          i++;
        }
      }
      prevKeyword = "";
      continue;
    }

    if (/[A-Za-z0-9_]/.test(ch)) {
      const start = i;
      while (i < len && /[A-Za-z0-9_]/.test(sql[i])) i++;
      const word = sql.slice(start, i).toUpperCase();

      if (word === "FROM" && parenDepth === 0 && prevKeyword !== "DISTINCT") {
        const tableName = readNextIdentifier(sql, i);
        if (tableName) {
          const upperTarget = tableName.toUpperCase();
          return Object.keys(schema).find(
            (schemaTableName) => schemaTableName.toUpperCase() === upperTarget,
          );
        }
        return undefined;
      }

      prevKeyword = word;
      continue;
    }

    prevKeyword = "";
    i++;
  }

  return undefined;
}
