# Set up and use Weixin

Use Settings → Messaging → Weixin. Ask the user to scan the code and follow the
prompt on their phone. If Weixin shows a verification code, have the user enter
it in Settings. The user then confirms the displayed masked account on the host.
Never request codes, tokens or pairing screenshots in chat. If pairing changes, ask the user to
review the current masked account and confirm it again in Settings.

Weixin accepts text, images and ordinary files from one paired user's private chat.
The same Bot conversation provides attachment previews and file handles on desktop.
Use the supplied image or file content when answering. An attachment failure rejects
the whole message. If the original submission is uncertain, check its receipt before
asking the user to resend. Groups and quoted-message authority are unsupported.
Pause retains pairing. Removal deletes local credentials. If settings shows Finish
removing connection, use that action to complete the original removal. The app
confirms the saved removal before deleting its credential.
If the connection changes while a removal confirmation is open, have the user
review the current connection and open a new confirmation.

## Commands and delivery

Each distinct valid private message, including attachments and standalone control commands, refreshes the local
window. Desktop/Telegram inputs neither close nor renew it. New shared output can
use remaining allowance regardless of its initiating entry; private Worker
transcripts and old history are not mirrored.

- `/r` or `/refresh`: continue retained unattempted reply parts and eligible recent
  progress; no model request or work replay.
- `/status`, `/help`: read local state or commands.
- `/stop`: request native interruption.
- `/approve`, `/answer`: decide the original pending request; see
  [Interactions](interactions.md).

First meaningful output is prompt; later short output is combined. Approvals,
questions and useful results take priority over progress/files. Native options
remain intact; a Runtime Final does not prove all Worker work is finished.

New input drops queued ordinary progress and nonurgent files. Important current
results may continue; results held by a paused/exhausted window need `/r`. That
command can recover progress from at most 128 current shared IM items within
twelve hours and since channel observation began. It does not traverse older
history or replay accepted, rejected or unknown sends.

The ten-send estimate and safety expiry are local policy, not guaranteed server
quota or billing. Each attempted text/card/file part counts, including rejection
or uncertainty; upload/typing do not. Acceptance does not prove phone display.

## Long replies and files

When full text cannot fit, Weixin can send a labelled excerpt of complete blocks.
A short desktop instruction may follow the business text when it fits in the same
message. Queue pressure and allowance changes do not add chat messages. An excerpt
does not confirm full delivery. `/r` can continue eligible retained parts without
replaying the preview. Use the desktop for content outside the delivery cache.

Files require existing Bot-owned Artifact handles, not paths in prose. If an
unattempted file was deferred, identify the needed file and expose that same owned
Artifact in a new reply. Inspect settings and original receipts for preparation,
upload and message outcomes. Unknown file/text delivery must not replay; use
[Recovery](recovery.md).
