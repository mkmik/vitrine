# End-to-end suites

Black-box tests against a running vitrine: MCP and OAuth over HTTP, and real
browsers (Playwright: Chromium, Firefox, WebKit) for the viewer, the page
runtime, markdown documents, the page hardening and sign-in.

| Suite | Covers |
|---|---|
| `mcp_test.py` | MCP tools, conflicts, edits, sharing, search |
| `oauth_test.py` | OAuth 2.1 for MCP clients: registration, PKCE, consent, rotation, reuse; pinned and public views (runs after `mcp_test`) |
| `browser_test.py` | shell, live reload, db / room / user across users and tabs, `sample` with consent |
| `shell_test.py` | the bar around a page: reload, source and bare-page links, copy link, copy as markdown, the page's `#hash` kept in the address bar both ways (three engines), the thumbnail dialog (current view, upload, refused file), the share dialog (people, levels, removal, general access) as other users see it, a page deleted while open |
| `offline_test.py` | saved copies first (`fromCache`), HTTP fallback, polling |
| `md_test.py` | markdown documents: rendering, sanitizer, images, links, reading position |
| `live_test.py` | live documents: the editor, typing, shortcuts, paste, two people typing at once (and random keys from both), cursors, an agent's `update` shown live, embeds (they run, take clicks, size themselves, can't take the focus), a viewer, offline edits kept across a reload and sent on reconnect, older versions, in three engines |
| `comments_test.py` | comments on documents: a selection becomes a thread, live to other people, replies, editing your own, resolve, showing resolved threads and reopening them, delete, who may comment; threads following their words through new versions, including a whole rewrite that moves one paragraph and drops another (and a version waiting while someone writes); the margin and the phone sheet; page and server reading the text alike in three engines |
| `page_comments_test.py` | comments on a page's elements: picking (the page never sees the click; an element its script drew picks its container), a thread's id going into the page without anyone's page loading again, marks and badges, replies live to others, agents reading the threads, a thread whose element an agent removed, in three engines |
| `placed_comments_test.py` | a page's own place for its comments (`<live-comments>`): threads beside their words in a margin, an overlay only while one is open, writing and answering there, a page's script that never gets the words, its dialog over them, a new layout, the panel where a narrow page has no place, in three engines |
| `flow_engine_test.py` | live texts in a page (`<live-text>`), the boxes: where the text breaks, keys and mouse over breaks, input methods, resizing, two people's random edits, in three engines side by side; against a simulated viewer, so it needs no server |
| `flows_test.py` | live texts in a page, in the viewer: typing together, the bar, versions that load nothing, a new layout while someone types (caret, focus and every key kept), readers and commenters, comments on words, offline, a text whose boxes are gone, in three engines side by side |
| `files_test.py` | files next to a page: sent with the `upload` tool's own curl command; scripts, modules, styles, images, audio, data, wasm and a worker load in the viewer, in older versions, signed out and in the bare page; a page can't fetch another's; files are saved, never opened as pages; new HTML keeps their addresses, so the browser's copies stay good; an element can be commented on, the thumbnail has the page's styles, in three engines side by side |
| `folders_test.py` | the artifacts list: tabs, type filter, search, list view, stars, folders (drag and drop, menus, rename, delete), deleting artifacts, and that they stay personal, in three engines |
| `mic_test.py` | the microphone: asked for each artifact, the sound a page gets has the right pitch, refused without the declaration, a click or a yes, off when the page stops it or another version loads (Chromium, which has a pretend microphone) |
| `harden_test.py` | WebRTC, child frames, self-navigation, popups and network hints, in three engines; fails against builds without the hardening |
| `auth_test.py` | sign-in methods (oidc against `mock_idp.py`, proxy headers / secret / JWT, dev) and the configurations that must refuse to start |

Run them with `e2e/run.sh` (SQLite) or `e2e/run.sh postgres`. Only failures
are printed; each suite ends with `FAILS: n`, and the script exits non-zero if
any suite failed. `browser_test`'s `sample` checks run only when
`VITRINE_LLM_URL` is set.
