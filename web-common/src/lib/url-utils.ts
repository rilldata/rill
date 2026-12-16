/**
 * Copies all parameters from the source URLSearchParams object to the target URLSearchParams object,
 * modifying the target object directly. Any existing parameters in the target with the same keys
 * will be overwritten.
 *
 * Note: Unlike mergeAndRetainParams, this function modifies the target object directly
 * instead of creating a new URLSearchParams object.
 *
 * @param fromSearchParams - The source URLSearchParams object
 * @param toSearchParams - The target URLSearchParams object that will be modified
 */
export function copyParamsToTarget(
  fromSearchParams: URLSearchParams,
  toSearchParams: URLSearchParams,
) {
  fromSearchParams.forEach((value, key) => {
    toSearchParams.set(key, value);
  });
}

export function copyWithAdditionalArguments(
  url: URL,
  args: Record<string, string>,
  deleteArgs: Record<string, boolean> = {},
) {
  const newUrl = new URL(url);
  for (const [key, value] of Object.entries(args)) {
    newUrl.searchParams.set(key, value);
  }
  for (const key of Object.keys(deleteArgs)) {
    newUrl.searchParams.delete(key);
  }
  return newUrl;
}

export function copySubsetParams(src: URLSearchParams, keys: Set<string>) {
  const newParams = new URLSearchParams();
  for (const key of keys) {
    if (!src.has(key)) continue;
    newParams.set(key, src.get(key)!);
  }
  return newParams;
}

/**
 * Copies `params` with the ones in `keys` replaced by `replacements`.
 * A key missing from `replacements` is removed.
 */
export function replaceParams(
  params: URLSearchParams,
  keys: Iterable<string>,
  replacements: URLSearchParams,
) {
  const newParams = new URLSearchParams(params);
  for (const key of keys) newParams.delete(key);
  copyParamsToTarget(replacements, newParams);
  return newParams;
}
