# Third-party notices

The compiled WebAssembly module contains the Go standard library and these dependencies of the existing NexusMeta resource parser:

- Go 1.27.4: BSD-style license, included as `dist/assets/GO-LICENSE.txt`. The matching upstream `wasm_exec.js` is copied unchanged from this toolchain.
- github.com/pelletier/go-toml/v2 v2.4.3: MIT license, included as `dist/assets/TOML-LICENSE.txt`.
- go.yaml.in/yaml/v3 v3.0.5: MIT and Apache 2.0 licenses, included as `dist/assets/YAML-LICENSE.txt`, the upstream `dist/assets/YAML-NOTICE.txt`, and the complete Apache 2.0 text in `dist/assets/APACHE-2.0.txt`.

The complete Apache text is vendored in `licenses/APACHE-2.0.txt` from https://www.apache.org/licenses/LICENSE-2.0.txt and copied into the distribution at build time. The YAML license and notice are copied unchanged from the pinned upstream module.

Exact build versions and asset hashes are recorded in `dist/assets/build-info.json`. No Modrinth launcher implementation or other Modrinth source code is included. Resource descriptor formats are interpreted by the existing NexusMeta parser.

Project-specific source and binaries are UNLICENSED; these third-party notices do not grant a license to the surrounding project.
