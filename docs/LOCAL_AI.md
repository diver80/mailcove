# Local AI Setup for MailCove (100% Private, 0 Cloud Tokens)

MailCove's AI features (email summaries, Quick-Reply chips, Compose/Reply AI Assist in the right-side dock, in-app translation, daily briefings, event & contact extraction, optional triage) work completely locally on Apple Silicon, Linux, and Windows — no email content ever leaves your machine. Encrypted or decrypted S/MIME and OpenPGP emails are strictly excluded from all AI requests.

---

## Option 1: MTPLX + Inkling-2-Mini (Recommended on Apple Silicon)

[MTPLX](https://github.com/youssofal/mtplx) runs **Inkling-2-Mini** natively on Apple Silicon via MLX with speculative decoding (MTP), fast tool calling, and long context — without Ollama's slowdowns on long email threads.

### 1. Install MTPLX

```bash
brew install youssofal/mtplx/mtplx
mtplx --version
```

### 2. Start the local model server

```bash
mtplx serve --model Youssofal/Inkling-2-Mini-MTPLX-Optimized-Speed
```

On the first run, MTPLX downloads the model (~17 GB) and starts an OpenAI-compatible server on `http://127.0.0.1:8000/v1` (model ID: `mtplx-inkling-2-mini-optimized-speed`).

*(Tip: stop `ollama serve` if it is running at the same time so both engines don't hold ~20 GB of unified memory simultaneously.)*

### 3. Configure MailCove

Open **Settings (`⌘,`) → AI & Sync → Standard AI** (the assistant, writing with AI, sorting and the scheduled triage all use it unless you give one of them its own provider):

- **Provider:** `openaicompat` *(on a localhost endpoint it gets the 300 s local timeout & the "Local (0 Cloud Tokens)" badge)*
- **Endpoint:** `http://127.0.0.1:8000/v1`
- **Model:** `mtplx-inkling-2-mini-optimized-speed` *(auto-loaded into the dropdown via `/v1/models`)*
- **API Key:** leave empty (no key required on localhost)
- Click **Save**

*(Optional: for strict server-side JSON schema enforcement in MTPLX you can install `llguidance` into MTPLX's venv, though MailCove v0.7.12+ automatically falls back gracefully without it.)*

### Bonus: Using the same MTPLX server with OpenCode / T3 Code

Not needed for MailCove itself, but if you also want to wire the same local MTPLX server into OpenCode (or T3 Code):

```bash
mtplx connect opencode
```

---

## Option 2: Ollama (macOS, Linux & Windows)

1. Install [Ollama](https://ollama.com) and pull a tool-capable model:
   ```bash
   ollama pull qwen3:4b
   # or a larger model like qwen2.5:14b
   ```
2. In MailCove open **Settings (`⌘,`) → AI & Sync → Standard AI**:
   - **Provider:** `ollama`
   - **Endpoint:** `http://127.0.0.1:11434` *(default)*
   - **Model:** pick any installed model from the dropdown
   - Click **Save**

---

## Option 3: llama.cpp / llamafile / LM Studio / Any OpenAI-Compatible Server

Any local server exposing `/v1/chat/completions` and `/v1/models` (llama-server, LM Studio, vLLM, MLX-LM) works out of the box:

- **Provider:** `openaicompat` (300 s timeout on localhost)
- **Endpoint:** `http://127.0.0.1:<port>/v1`
- **API Key:** leave blank for localhost

## One Standard AI, Overrides Only Where Needed

Settings → AI & Sync starts with the **Standard AI**. *AI assistant & writing*, *sorting* (triage scan) and the *scheduled AI triage* use it until you tick *Own AI for …* in their section. The provider switch in the AI panel only applies to the current session; the panel marks it and offers *Save as standard* or *Reset*.

## Scheduled AI Triage: Prefer a Local Model

The scheduled AI triage (Settings → AI & Sync → **Scheduled AI triage**) sends batches of 25 mails (sender, subject, a 400-character snippet) to the chosen provider several times a day. That is the feature where a local model pays off most: no mail content leaves your machine and there is no token bill. The settings section shows whether the job runs locally (`✓`) or on a cloud service (`⚠`).

Recommended start:

- **Provider:** the standard AI, set to the local MTPLX/Ollama/llama.cpp backend from above (or tick *Own AI for the scheduled triage* to use a different one only here).
- **Schedule:** 3× daily (`0 7,12,17 * * *`).
- **Autonomy:** *Label & mark as read* — star, to-do and mark-as-read run automatically; archive, snooze and trash wait for you: in the review dialog, or in the AI folders under Focus (one per action), where `o` applies and `⇧O` dismisses the open mail's suggestion.
- **Minimum confidence:** 90 %.
- **Autonomous until:** your last day off; afterwards the job only suggests again.

Cloud providers work too, but need an explicit, lasting consent per provider. Encrypted mail never reaches any provider.
