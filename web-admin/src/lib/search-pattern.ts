/**
 * Builds a SQL ILIKE pattern that matches the search text as a literal, case-insensitive substring.
 * Returns undefined for an empty search, so no filter is applied.
 */
export function toSubstringSearchPattern(searchText: string) {
  return searchText ? `%${searchText.replace(/[\\%_]/g, "\\$&")}%` : undefined;
}
