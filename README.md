# muse-bridge

A local HTTP API for [Meta Muse](https://about.fb.com/news/2026/09/introducing-muse-personal-ai-agent)
over WhatsApp. Your scripts and AI agents can send a task to Muse and get the reply back as JSON.

The bridge is a linked WhatsApp device on your own number. It is one Go file (about 460 lines) on
top of [whatsmeow](https://github.com/tulir/whatsmeow). It also has a small Python client.

> [!WARNING]
> **Your WhatsApp account can be banned.** This is an unofficial WhatsApp client. The WhatsApp
> Terms of Service do not permit unofficial clients or automated use, and the penalty is a
> disabled account. Use a spare number if you can. Keep the volume low. The bridge sends
> messages only to Muse and never to people, but that does not make it permitted.
> You use it at your own risk.

## What it does

- `POST /ask` sends a prompt to Muse and waits until Muse stops writing. Then it returns all
  the reply messages as one JSON response.
- It saves the files that Muse sends (CSV, documents, images, video, voice notes, stickers) to
  `files/` and gives you the path.
- It reads only the Muse chat. It ignores the content of all your other chats and does not store it.
- It listens on `127.0.0.1` only.

## Requirements

- A WhatsApp account with Muse enabled. Muse is in testing and is available only in some
  countries ([WhatsApp Help Center](https://faq.whatsapp.com/1131618509041969)).
- Go 1.27.3 or later, to build (the version in `go.mod`). Tested on Windows 11. Linux and macOS
  should work, but they are not tested.
- Python 3.9 or later for the optional client. It uses the standard library only.

## Setup

1. Build the bridge:

   ```bash
   git clone https://github.com/iso2kx/muse-bridge
   cd muse-bridge
   CGO_ENABLED=0 go build -o muse-bridge .     # muse-bridge.exe on Windows
   ```

2. Start it. Run it from the folder where you want to keep its data:

   ```bash
   ./muse-bridge
   ```

3. Open <http://127.0.0.1:3917/qr>. On your phone, go to **WhatsApp > Linked devices > Link a
   device** and scan the code. The page shows a new code every few seconds until you scan one.

4. Wait until `/health` shows `"connected": true` and `"wasaReady": true`. After you link the
   device, `wasaReady` can stay `false` for some time. You cannot send prompts until it is `true`.

   ```bash
   curl http://127.0.0.1:3917/health
   ```

The bridge keeps the login in `wa.db`. Anyone who has this file can use your WhatsApp account.
Do not share it and do not commit it.

## Use it

With the Python client:

```bash
python client/muse.py status                      # health; starts the bridge if it is not running
python client/muse.py ask "What are my 3 most liked Instagram posts this month?"
python client/muse.py send "Remind me to call the bank at 5 pm"   # do not wait for a reply
python client/muse.py read -n 10                  # last 10 messages of the Muse chat
```

`ask` exits with code 2 when Muse does not reply before `--timeout`. Muse can reply later. Use
`read` to see the reply.

With HTTP:

| Method and path | Body or query | Returns |
|---|---|---|
| `GET /health` | | `{connected, museJid, qrPending, wasaReady}` |
| `GET /qr` | | An HTML page with the current QR code |
| `POST /send` | `{"text": "..."}` | `{"id": "..."}` |
| `POST /ask` | `{"text": "...", "timeout": 600, "settle": 20}` | `{"sentId", "replies": [{id, fromMe, ts, text, file?}], "timedOut"}` |
| `GET /history` | `?n=20` | The last `n` messages of the Muse chat |

`/ask` returns when Muse has been quiet for `settle` seconds, or when `timeout` seconds have passed.
You can run only one `/ask` at a time. A second one gets a `busy` error, so replies to two prompts
cannot mix.

### Settings

| Variable | Used by | Default |
|---|---|---|
| `MUSE_BRIDGE_ADDR` | bridge | `127.0.0.1:3917`. The API has no authentication, so keep it on localhost. |
| `MUSE_DEBUG=1` | bridge | Off. Prints the field names of each Muse message. It never prints the content. |
| `MUSE_BRIDGE_URL` | client | `http://127.0.0.1:3917` |
| `MUSE_BRIDGE_DIR` | client | The folder above `client/`. The client starts the bridge from this folder. |

### Files the bridge writes

All files go in the folder where you start the bridge:

- `wa.db`: the WhatsApp login. Keep it private.
- `muse-chat.jsonl`: the Muse chat transcript.
- `files/`: the attachments that Muse sends.

`.gitignore` excludes all three.

## What we learned

Most of the protocol work is in whatsmeow. We found these points while we made the bridge work.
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
- The bridge controls one Muse chat for one account.
- The Muse chat in WhatsApp is separate from the chat in the Muse app. Messages that you send
  through the bridge do not show in the Muse app.
- Muse can do actions on your connected accounts, for example post to Instagram. Your prompt is
  the instruction. Read your prompt before you send it.

## Tests

```bash
go test ./...
```

The tests cover reply parsing, attachment detection, safe file names, the transcript reader and
the order of streamed replies. They do not connect to WhatsApp.

## Related projects

- [whatsmeow](https://github.com/tulir/whatsmeow): the WhatsApp library that this bridge uses.
- [mautrix-whatsapp](https://github.com/mautrix/whatsapp): a WhatsApp-to-Matrix bridge. It
  also supports Muse.
- [wa-metaai](https://github.com/amita-seal/wa-metaai): Meta AI (not Muse) on WhatsApp as an
  OpenAI-compatible API.

## License

MIT. See [LICENSE](LICENSE). whatsmeow is licensed under MPL-2.0.

This project is not affiliated with Meta or WhatsApp.
