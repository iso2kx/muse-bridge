<p align="center">
  <img src="assets/banner.png" alt="muse-bridge: a local HTTP API for Meta Muse over WhatsApp" width="100%">
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-3ee39a?style=flat-square" alt="MIT license"></a>
  <img src="https://img.shields.io/badge/go-1.27-5b9bff?style=flat-square&logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/client-Python%203.9%2B%20·%20stdlib-a98bff?style=flat-square&logo=python&logoColor=white" alt="Python 3.9+ client, standard library only">
  <img src="https://img.shields.io/badge/built%20on-whatsmeow-25d366?style=flat-square" alt="Built on whatsmeow">
  <img src="https://img.shields.io/badge/status-unofficial-f0a020?style=flat-square" alt="Unofficial">
</p>

<p align="center">
  <b>Send a task to Muse. Get the reply back as JSON.</b><br>
  For scripts and AI agents that want Meta's personal agent as a tool.
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#api">API</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#what-we-learned">What we learned</a> ·
  <a href="#limits">Limits</a>
</p>

---

> [!WARNING]
> **Your WhatsApp account can be banned.** This is an unofficial WhatsApp client. The WhatsApp
> Terms of Service do not permit unofficial clients or automated use, and the penalty is a
> disabled account. Use a spare number if you can. Keep the volume low. The bridge sends
> messages only to Muse and never to people, but that does not make it permitted.
> You use it at your own risk.

## Why

[Muse](https://about.fb.com/news/2026/09/introducing-muse-personal-ai-agent) is Meta's personal
AI agent. It can act on the accounts that you connect to it, for example Instagram. You can talk to
Muse in the Muse app or in WhatsApp, but there is no public API.

muse-bridge gives Muse an API. It runs as a linked WhatsApp device on your own number and exposes
a small HTTP server on `127.0.0.1`. Your agent sends a prompt and gets Muse's full reply, with
any files, as one JSON response.

- **One call per task.** `POST /ask` waits until Muse stops writing, then returns all its messages.
- **Files included.** CSV files, documents, images, video, voice notes and stickers are saved to
  `files/`, and the reply gives you the path.
- **Private by default.** It reads only the Muse chat, and it does not store the content of
  your other chats. It listens on localhost only.
- **Small.** One Go file of about 460 lines on top of [whatsmeow](https://github.com/tulir/whatsmeow),
  plus an optional Python client that uses only the standard library.

## Quick start

You need:

- A WhatsApp account with Muse enabled. Muse is in testing and is available only in some
  countries ([WhatsApp Help Center](https://faq.whatsapp.com/1131618509041969)).
- Go 1.27.3 or later, to build (the version in `go.mod`).
- Python 3.9 or later, if you want to use the client.

**1. Build**

```bash
git clone https://github.com/iso2kx/muse-bridge
cd muse-bridge
CGO_ENABLED=0 go build -o muse-bridge .     # muse-bridge.exe on Windows
```

**2. Run.** Start it from the folder where you want to keep its data.

```bash
./muse-bridge
```

**3. Link.** Open <http://127.0.0.1:3917/qr>. On your phone, go to
**WhatsApp › Linked devices › Link a device** and scan the code. The page shows a new code
every few seconds until you scan one.

**4. Wait for `wasaReady`.** After you link the device, `wasaReady` can stay `false` for some
time. You cannot send prompts until it is `true`.

```console
$ curl http://127.0.0.1:3917/health
{"connected":true,"museJid":"1807055946647697@bot","qrPending":false,"wasaReady":true}
```

**5. Ask**

```bash
python client/muse.py ask "What are my 3 most liked Instagram posts this month?"
```

> [!CAUTION]
> The bridge keeps your WhatsApp login in `wa.db`. Anyone who has this file can use your
> WhatsApp account. Do not share it and do not commit it. `.gitignore` excludes it.

## Python client

```bash
python client/muse.py status                    # health; starts the bridge if it is not running
python client/muse.py ask "<task>"              # send, wait, print the reply
python client/muse.py ask "<task>" --timeout 900 --settle 30
python client/muse.py send "<task>"             # send and do not wait
python client/muse.py read -n 10                # last 10 messages of the Muse chat
```

| Exit code | Meaning |
|:-:|---|
| `0` | Muse replied |
| `1` | Bridge error (not running, not linked, busy) |
| `2` | No reply before `--timeout`. Muse can still reply later: use `read`. |

## API

| Method and path | Body or query | Returns |
|---|---|---|
| `GET /health` | | `{connected, museJid, qrPending, wasaReady}` |
| `GET /qr` | | An HTML page with the current QR code |
| `POST /send` | `{"text": "..."}` | `{"id": "..."}` |
| `POST /ask` | `{"text": "...", "timeout": 600, "settle": 20}` | `{sentId, replies, timedOut}` |
| `GET /history` | `?n=20` | The last `n` messages of the Muse chat |

`/ask` returns when Muse has been quiet for `settle` seconds, or when `timeout` seconds have passed.
Only one `/ask` can run at a time. A second one gets a `busy` error, so replies to two prompts
cannot mix.

The shape of an `/ask` response:

```jsonc
{
  "sentId": "<id of your prompt>",
  "replies": [
    { "id": "<message id>", "fromMe": false, "ts": 1794560914456, "text": "<Muse's text>" },
    { "id": "<message id>", "fromMe": false, "ts": 1794560921003,
      "text": "[file] /path/to/files/<id>-posts.csv", "file": "/path/to/files/<id>-posts.csv" }
  ],
  "timedOut": false
}
```

### Settings

| Variable | Used by | Default |
|---|---|---|
| `MUSE_BRIDGE_ADDR` | bridge | `127.0.0.1:3917`. The API has no authentication, so keep it on localhost. |
| `MUSE_DEBUG=1` | bridge | Off. Prints the field names of each Muse message. It never prints the content. |
| `MUSE_BRIDGE_URL` | client | `http://127.0.0.1:3917` |
| `MUSE_BRIDGE_DIR` | client | The folder above `client/`. The client starts the bridge from this folder. |

### Files the bridge writes

All files go in the folder where you start the bridge. `.gitignore` excludes all of them.

| File | Contents |
|---|---|
| `wa.db` | The WhatsApp login. Keep it private. |
| `muse-chat.jsonl` | The Muse chat transcript |
| `files/` | The attachments that Muse sends |

## How it works

```mermaid
sequenceDiagram
    autonumber
    participant A as Your agent
    participant B as muse-bridge
    participant W as WhatsApp
    participant M as Muse
    A->>B: POST /ask {"text": "..."}
    B->>W: prompt, WASA-encrypted (whatsmeow)
    W->>M: deliver
    M-->>W: first part of the reply (AIRichResponseMessage)
    W-->>B: reply
    M-->>W: MESSAGE_EDIT with the full text
    W-->>B: edit, stored under the first message's ID
    M-->>W: CSV / image (optional)
    W-->>B: file, saved to files/
    Note over B: no new message for settle seconds
    B-->>A: {"replies": [...], "timedOut": false}
```

## What we learned

whatsmeow does most of the protocol work. We found these points while we made the bridge work.
We tested them in November 2026, and WhatsApp can change them at any time.

1. **Muse replies only to WASA-encrypted prompts.** WhatsApp shows a plaintext prompt as
   delivered and read, but Muse does not reply to it. There is no error. Our first bridge used
   [Baileys](https://github.com/WhiskeySockets/Baileys), which sent plaintext at that time.
   whatsmeow encrypts messages to `types.MuseJID` (`1807055946647697@bot`) automatically.
2. **You cannot send until the WASA root secret arrives.** It comes from your phone through
   app-state sync after you link the device. `/health` shows it as `wasaReady`.
3. **Replies are not plain text.** Muse sends an `AIRichResponseMessage`. The text is in
   `submessages[].messageText`, or in the JSON in `unifiedResponse.data`. If you read only
   `conversation`, you get empty replies.
4. **Replies arrive as a stream.** Muse sends the first part of the reply, then a
   `protocolMessage` of type `MESSAGE_EDIT` with the full text. The edit uses the ID of the first
   message as its key. Store the reply under that ID, or each answer shows two times.
5. **Some protocol messages carry no content.** Messages of type `AI_METADATA_OPERATION` have no
   text for you, so the bridge ignores them.
6. **Ask for a file when you need a lot of data.** In our tests, a chat reply listed at most about
   25 items. Muse can send a CSV file instead, and the bridge saves it to `files/`.
7. **Captions can come as separate messages.** In one test, Muse sent an image and then sent its
   caption as a separate text message. Read the messages next to a file, not only the file.

If Muse sends a message type that the bridge cannot read, the bridge prints a `[muse-drop]` line
with the field names to standard output. To add support for the type, change `textOf` or
`mediaOf` in `main.go` and add a test case to `main_test.go`.

## Limits

- The bridge reads only the text parts of a rich reply. It does not read tables, code blocks
  or images inside a rich reply.
- We tested images live. Video, voice notes and stickers use the same code, but we did not test
  them live.
- Tested on Windows 11. Linux and macOS should work, but they are not tested.
- The bridge controls one Muse chat for one account.
- The Muse chat in WhatsApp is separate from the chat in the Muse app. Messages that you send
  through the bridge do not show in the Muse app.
- Muse can do actions on your connected accounts, for example post to Instagram. Your prompt is
  the instruction. Read your prompt before you send it.
- WhatsApp logs out linked devices that are not used for some weeks. Guides that quote WhatsApp
  Help give 30 days for an idle linked device, and 14 days if you do not open WhatsApp on your
  phone. Then `/health` shows `connected: false`, and you must scan a new QR code. Send a prompt
  from time to time to keep the link active.

## Tests

```bash
go test ./...
```

The tests cover reply parsing, attachment detection, safe file names, the transcript reader and
the order of streamed replies. They do not connect to WhatsApp.

## Related projects

| Project | What it is |
|---|---|
| [whatsmeow](https://github.com/tulir/whatsmeow) | The Go WhatsApp library that this bridge uses |
| [mautrix-whatsapp](https://github.com/mautrix/whatsapp) | A WhatsApp-to-Matrix bridge. It also supports Muse. |
| [wa-metaai](https://github.com/amita-seal/wa-metaai) | Meta AI (not Muse) on WhatsApp as an OpenAI-compatible API |

## License

MIT. See [LICENSE](LICENSE). whatsmeow is licensed under MPL-2.0.

<sub>This project is not affiliated with, endorsed by or supported by Meta or WhatsApp.</sub>
