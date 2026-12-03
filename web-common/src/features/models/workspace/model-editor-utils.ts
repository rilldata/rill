const FROM_CLAUSE_PATTERN =
  /\bFROM\b\s+(?:"((?:[^"]|"")+)"|`([^`]+)`|\[([^\]]+)\]|(\w+))/;

export function getTableNameFromFromClause(
  sql: string,
  schema: { [table: string]: string[] },
): string | undefined {
  if (!sql || !schema) return undefined;

  const match = sql.toUpperCase().match(FROM_CLAUSE_PATTERN);
  if (!match) return undefined;

  const tableName = match.slice(1).find((group) => group !== undefined);
  if (!tableName) return undefined;

  // Doubled double-quotes are escape sequences inside a quoted identifier
  const unescapedTableName =
    match[1] !== undefined ? tableName.replace(/""/g, '"') : tableName;

  // Get the tableName from the schema map, so we can use the correct case
  return Object.keys(schema).find(
    (schemaTableName) => schemaTableName.toUpperCase() === unescapedTableName,
  );
}
