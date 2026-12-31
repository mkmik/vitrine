# Shared data, presence and AI

An ordinary page is the same for everybody, and forgets everything when it is closed. In vitrine a page can also have these
four abilities:

- `user`: know who is looking;
- `db`: store data that all readers share;
- `room`: see who else has the page open;
- `sample`: ask an AI model.

The names and functions are those of Claude's artifacts. What differs or is missing here is in [What is
missing](../status.md).

## A poll

This page asks a question and shows the votes. It uses `user` and `db`:

```html
<!doctype html>
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Lunch</title>
<h1>Lunch on Friday?</h1>
<button value="pizza">Pizza</button>
<button value="soup">Soup</button>
<p id="result">Sign in to vote.</p>
<script type="module">
  const db = await claude.use('db');
  const user = await claude.use('user');
  if (db) {
    const me = await user.id();
    for (const b of document.querySelectorAll('button'))
      b.onclick = () => db.doc('votes/' + me).set({ choice: b.value });
    db.collection('votes').onSnapshot(s => {
      const count = c => s.docs.filter(d => d.data().choice === c).length;
      result.textContent = `Pizza ${count('pizza')}, soup ${count('soup')}`;
    });
  }
</script>
```

`claude.use('db')` asks for an ability. The answer is `null` if it isn't available: the page is shown without the viewer,
the reader isn't signed in, or the agent didn't declare it (see below). The page then still shows the question.

**Storing.** The store holds *documents*, which are small JSON objects. Each one has a path. `votes/` + `me` is a document
in the *collection* `votes`, named after the reader's id. If you change your mind, the new vote replaces the old one.

**Reading.** `onSnapshot` calls the function once with all votes, and again each time somebody votes. Everybody who has the
page open sees the numbers change.

**One document for each person.** It would be shorter to keep one document with the two totals. But if two people vote at the
same moment, both read "3" and both write "4", and one vote is lost. With a document for each person, nobody writes to
another's.

## Declaring abilities

The agent lists the abilities that a page may use in the `capabilities` argument of `create`:

```json
{"db": {}, "user": {}}
```

`declare` changes the list later. It replaces the whole list, so adding `room` means sending all three.

## Who may write what

Only people who are signed in can use `db`. With `"db": {}`, those with *view* access can read all documents, and those with
*interact* access can also write all of them. In the poll above, a reader who knows some JavaScript could change the votes of
others. Rules prevent that:

```json
{"user": {}, "db": {"rules": [
  {"path": "votes", "read": "view", "write": "owner"},
  {"path": "votes/{self}", "write": "interact"}
]}}
```

The first rule says that people with *view* access can read the votes, and only the artifact's owner can write them. The second
one adds an exception: `{self}` stands for the reader's own id. So a person with *interact* access can write one document, the one
that is named after them.

Paths under `data/users/<id>/`, where `<id>` is what `user.id()` returns, are private to that person without a rule. Even the
owner of the page can't read them. A page can declare a rule for `data/users` that opens them, so this protects readers from
each other and not from the author of the page.

## What survives a new version

The data belongs to the artifact, and not to a version of it. If the agent changes the poll's colours, the votes are still
there. Restoring an old version, or sharing a fixed one, doesn't bring back old data either.

An agent that changes the format of the data has to expect documents in the old format.

A document can be 256 KB, and an artifact can have 25,000 of them.

## Who is here

`room` is for things that matter only now, such as the mouse pointers of other people. Nothing is stored.

```js
const room = await claude.use('room');
onpointermove = e => room?.presence({ x: e.clientX, y: e.clientY });
room?.onPeers(({ peers }) => drawPointers(peers));
```

`room.emit(topic, data)` sends a message to everybody who has the page open, and `room.on(topic, fn)` receives it. Only people
with edit access can send, unless the page opens a topic to others: `{"room": {"topics": {"cheer": "interact"}}}`.

## Asking a model

```js
const sample = await claude.use('sample');
const { text } = await sample('Suggest a soup for: ' + weather);
```

Before the first question, the viewer asks the reader for permission. The model sees only the text that the page sends.

This works only if the server's owner has [connected a model](../running/settings.md#ai-in-pages). The questions of all readers
are paid for by the server's owner, with a limit for each person.

## Hearing the reader

A page that declares `{"microphone": {}}` can use the microphone with the browser's own call:

```js
const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
```

This has to follow a click or a key press. The viewer asks the reader for permission the first time, for this artifact only, and
the browser may then ask for the whole site. A page that doesn't declare it is refused.

Chrome doesn't give the microphone to a page in a sandbox. So the viewer around the page records, and passes the sound on. It
stops when the page stops the track, when another version loads, and when the reader leaves.

## Names and emails

`user.id()` gives an id that says nothing about the person. The page gets names only if it declares
`{"user": {"scopes": ["profile"]}}`, and emails with `["profile", "email"]`.

## The complete reference

The `guide` tool has all functions, limits and errors, written for agents. You can read it too. The topics are `db`, `room`,
`sample`, `user`, `microphone` and `patterns`:

```sh
curl https://artifacts.example.com/api/v1/tools/guide \
  -H "Authorization: Bearer $TOKEN" -d '{"topic": "db"}' | jq -r .text
```
