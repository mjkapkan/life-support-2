#!/bin/sh
# Builds the test version of the page into demo/public: the controller and its
# simulator compiled to WebAssembly, plus the real page, as static files.
# Deploy with: firebase deploy --only hosting
set -e
cd "$(dirname "$0")"
rm -rf public
mkdir public
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o public/heating.wasm ..
root=$(go env GOROOT)
cp "$root/misc/wasm/wasm_exec.js" public/ 2>/dev/null || cp "$root/lib/wasm/wasm_exec.js" public/
cp shim.js public/
# The real page, with the simulator loaded before the page's own script.
sed -e 's|^<script>$|<script src="wasm_exec.js"></script>\n<script src="shim.js"></script>\n<script>|' \
	-e 's|<title>Heating</title>|<title>Heating (test version)</title>|' ../ui/index.html >public/index.html
grep -q 'shim.js' public/index.html
ls -l public
