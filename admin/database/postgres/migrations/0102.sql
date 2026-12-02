-- Store project subpaths in their canonical form, as CreateProject and UpdateProject now do (see fileutil.NormalizeRepoSubpath):
-- relative to the repository root, without leading or trailing slashes, and without "." elements.
-- This covers the forms the CLI passed through from --subpath, such as "./sub", "/sub" and "sub/". Paths with ".." elements are left as they are.
UPDATE projects
SET subpath = btrim(regexp_replace(regexp_replace('/' || subpath || '/', '/(\./)+', '/', 'g'), '/+', '/', 'g'), '/')
WHERE subpath <> '';
