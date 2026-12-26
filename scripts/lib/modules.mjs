import { statSync } from 'node:fs';
import { isAbsolute, join, resolve } from 'node:path';

// Explicit go mod download path@version ignores local replacements and tries
// to fetch their synthetic versions remotely. Go build resolves those from
// the checked workspace; only remote requirements need explicit downloads.
export function explicitModuleDownloads(module, cwd) {
  return (module.Require ?? []).flatMap(({ Path, Version }) => {
    const replacement = (module.Replace ?? []).find(({ Old }) =>
      Old?.Path === Path && (!Old.Version || Old.Version === Version));
    if (!replacement) return [Path + '@' + Version];
    const path = replacement.New?.Path;
    if (!path || replacement.New.Version || (!path.startsWith('.') && !isAbsolute(path))) {
      return [Path + '@' + Version];
    }
    const manifest = join(resolve(cwd, path), 'go.mod');
    if (!statSync(manifest, { throwIfNoEntry: false })?.isFile()) {
      throw new Error('Local Go replacement is missing: ' + replacement.Old.Path + '.');
    }
    return [];
  });
}
