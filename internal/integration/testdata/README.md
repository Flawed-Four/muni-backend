# Test fixtures

`create_note.ogg` is a spoken command for the assistant's audio tests. It
says, in Indonesian:

> Buat catatan baru berjudul Belanja dengan isi susu dan telur.

It was made with Gemini TTS (`gemini-3.8-flash-tts`, voice `Kore`) from
exactly that sentence; the TTS model speaks every word it is given, so the
request must not contain instructions. The WAV it returned was trimmed and
encoded as mono Ogg Opus:

```bash
ffmpeg -i speech.wav \
  -af "silenceremove=start_periods=1:start_threshold=-45dB,areverse,silenceremove=start_periods=1:start_threshold=-45dB,areverse" \
  -ac 1 -ar 16000 -c:a libopus -b:a 24k create_note.ogg
```
