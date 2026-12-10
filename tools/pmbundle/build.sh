#!/bin/sh
# Rebuilds ../../web/pm.js from the versions pinned in package-lock.json.
set -e
cd "$(dirname "$0")"
npm ci --no-audit --no-fund
{
  echo "/* ProseMirror (MIT, https://prosemirror.net), bundled by tools/pmbundle: $(node -p "Object.entries(require('./package.json').devDependencies).filter(e => e[0] !== 'esbuild').map(e => e.join('@')).join(' ')") */"
  npx esbuild entry.js --bundle --format=iife --global-name=PM --minify --legal-comments=none --target=es2019
} > ../../web/pm.js
echo "wrote web/pm.js ($(wc -c < ../../web/pm.js) bytes)"
