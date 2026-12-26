const version = '11.25.0';
const [major, minor] = process.versions.node.split('.').map(Number);
if (!((major === 22 && minor >= 19) || (major === 24 && minor >= 11) || major >= 26)) {
  console.error('Use Node.js ^22.19.0 || ^24.11.0 || >=26.0.0.');
  process.exit(1);
}
if (!new RegExp(`^pnpm/${version.replaceAll('.', '\\.')}(?:\\s|$)`).test(process.env.npm_config_user_agent ?? '')) {
  console.error(`Use pnpm ${version}.`);
  process.exit(1);
}
