# Ask Lab

Ask Lab is an optional owner-only Speak endpoint. It takes a transcript, saves
the request, and returns `202` without waiting for OpenCode. One background
worker delivers requests to the configured OpenCode Assistant chat and sends its
final reply through the Home Assistant companion app or a private ntfy topic. If the
Assistant chat is deleted, Speak recreates it and stores the replacement as its default.
The existing dictation shortcut and transcription routes are unchanged.

## Server setup

Before enabling ingress, set up a dedicated **Assistant** chat in the intended
OpenCode workspace. It receives the original transcript and uses its normal
tools and approval rules. Speak does not approve tool requests, change models,
or select a different session on the phone's behalf. A pending approval can
generate a separate phone notification while the request is still running.
Treat the voice key like access to the selected agent and keep it private.

Add the following in a private deployment override or secret environment:

| Variable | Value |
|---|---|
| `SPEAK_VOICE_KEY` | Separate randomly generated secret, at least 32 characters. If omitted, the endpoint is disabled. |
| `SPEAK_VOICE_STATE_DIR` | Dedicated persistent directory, e.g. `/var/lib/speak/voice`, writable by container UID 10001. Mount it read-write alongside the read-only models. Use one Speak replica per state directory. |
| `SPEAK_VOICE_OPENCODE_URL` | Private HTTPS base URL for the existing OpenCode API, reachable from Speak. |
| `SPEAK_VOICE_OPENCODE_AUTH` | Authorization header value for that private upstream, if required. |
| `SPEAK_VOICE_SESSION` | Exact `ses_…` identifier for Assistant. This operator value is authoritative: changing it on restart overrides any persisted replacement. |
| `SPEAK_VOICE_ASSISTANT_AGENT` | Optional agent ID used when recreating the chat. |
| `SPEAK_VOICE_ASSISTANT_MODEL_PROVIDER`, `SPEAK_VOICE_ASSISTANT_MODEL_ID`, `SPEAK_VOICE_ASSISTANT_MODEL_VARIANT` | Optional configured model defaults for recreation. Lightweight template is also read from the existing chat and persisted. |
| `SPEAK_VOICE_ASSISTANT_DIRECTORY` | Absolute workspace directory for a recreated chat. |
| `SPEAK_VOICE_HOME_URL`, `SPEAK_VOICE_HOME_TOKEN`, `SPEAK_VOICE_PHONE_SERVICE` | Home Assistant HTTPS URL, private API token, and registered `mobile_app_…` notification service. Used only to send notifications. |
| `SPEAK_VOICE_PUSH_URL`, `SPEAK_VOICE_PUSH_TOKEN` | Alternative to Home Assistant: authenticated ntfy topic URL and topic-scoped publisher token. |

Expose only `POST /v1/voice/requests` on Speak's HTTPS hostname, with a small
body limit. The OpenCode origin stays private. Do not use the transcription
Bearer key for voice commands. Test the configured notification channel with a
locked iPhone on mobile data before relying on it.

Successful requests are acknowledged after being written to persistent disk.
Reuse the same ID and transcript for retries. OpenCode receives the same message
ID on every delivery attempt. The state directory also stores `session.json` with the
operator session, active (possibly replacement) session, any pending replacement ID,
and the Assistant template. A replacement create uses a persisted candidate `ses_…`
ID and OpenCode's idempotent create semantics, so restart/retry does not create a second
chat. Only an authoritative OpenCode 404 with `SessionNotFoundError` triggers recreation;
timeouts, 401/403 and 5xx responses are retried and never treated as deletion.

If a request was already submitted (or its submission outcome may be uncertain because
Speak stopped between the prompt POST and its checkpoint), Speak never replays it to the
new chat. The notification reports that completion could not be verified; subsequent
fresh requests use the replacement chat. Pending prompts use the message ID
`msg_voice_<request-id>`; retries are idempotent while the original chat still exists.
The notification body is plain text: Markdown bold/italic/headings/links/code fences are
stripped before sending, lists and line breaks are kept, and the result is trimmed to 420
Unicode runes after conversion. The full original reply stays in the OpenCode chat.

A failed push is retried from the saved result;
if Speak restarts just after ntfy accepted a notification, a duplicate push is
possible. Completed jobs retain only request metadata and a transcript digest
for approximately 24 hours. Pending jobs retain the text until notification;
the OpenCode chat separately retains the conversation. Use a private topic and
hide lock-screen previews if replies may contain private information.

## iPhone handoff

1. **Duplicate** the working **Speak** shortcut and name the copy **Ask Lab**.
   Keep the existing recording and transcription actions through the point where
   they produce transcript text. Keep the current language choice if needed. Do
   not add an action-versus-dictation menu; opening Ask Lab is that choice.
2. Replace the clipboard and Notes actions in the copy with a POST to
   `https://<speak-host>/v1/voice/requests`. Use the separate voice key from the
   owner, supplied privately. Send JSON with `id` (a fresh UUID generated once
   per recording) and `text` (the transcript). Keep an ID unchanged if retrying
   the same submission.
3. Show **Request accepted** only if the response has `status: accepted`.
   Otherwise show a send error. End the shortcut immediately after that. The
   configured push app receives the result independently of the shortcut. On
   the Homelab deployment, the notification comes from Home Assistant.
4. Keep both existing Back Tap actions. Start Ask Lab from a Home Screen
   shortcut icon or Siri by saying **Ask Lab**. No button or Back Tap changes
   are required.
5. On the phone, ask a read-only question while off Wi-Fi, lock the phone as
   soon as the acknowledgement appears, and verify the matching push. Verify
   the same command and result are recorded in Assistant. Try a second
   command and confirm ordinary Speak still copies and saves dictation as before.

Example request body (the transcript is text, not audio):

```json
{"id":"01234567-abcd-ef01-2345-6789abcdef01","text":"How much space is left on the backup drive?"}
```
