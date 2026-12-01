const FROM_CLAUSE_PATTERN =
  /\bFROM\b\s+(?:"([^"]+)"|`([^`]+)`|\[([^\]]+)\]|(\w+))/;

export function getTableNameFromFromClause(
  sql: string,
  schema: { [table: string]: string[] },
): string | undefined {
  if (!sql || !schema) return undefined;

  const match = sql.toUpperCase().match(FROM_CLAUSE_PATTERN);
  const tableName = match
    ? match.slice(1).find((group) => group !== undefined)
    : undefined;
  if (!tableName) return undefined;

  // Get the tableName from the schema map, so we can use the correct case
  for (const schemaTableName of Object.keys(schema)) {
    if (schemaTableName.toUpperCase() === tableName) {
      return schemaTableName;
    }
  }

  return undefined;
}
