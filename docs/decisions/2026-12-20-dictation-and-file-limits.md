# Limits for transcription and incoming files

As of: 2026-12-20 · Occasion: security review 2026-12-20, findings S07 (transcription without a limit on concurrency)
and S08 (free space checked per file, not across all running transfers).

## Decision

### Transcription

- On a machine **one transcription runs at a time**, its own and those for neighbors together (`transcribeRun`).
  whisper.cpp loads the model on every call and occupies GPU or CPU; two at once are no faster than one after the other.
- Behind the running one, **two requests from neighbors may wait** (`TranscribeQueue`); the machine refuses every further
  one at once, with the message "the transcription queue on … is full (3 places taken) – try again in a moment". The
  place in the queue is taken before the recording (up to 19 MiB) is read: refused requests hold no memory.
- **One place per neighbor** (`takeTranscribeSlot`, `transcribeBy`): a neighbor has at most one request at a time, the
  machine refuses the second ("… already waiting or running … – let that one finish first"). Because the place is taken
  before the payload, a neighbor could otherwise fill the whole queue with three silent requests without anything
  running. A dictation sends one recording after the other anyway.
- The own dictation waits in the queue without a place limit: there is at most one per machine (phase "transcribing"),
  and it should not fail because of foreign requests.
- A transcription for a neighbor runs with the context of the connection (`channel.Request.UntilHangup`): if the
  neighbor closes the connection, the whisper process ends. Before, it ran with the service's context until the deadline
  of 120 s.
- **A read deadline is not a hangup.** `UntilHangup` clears the connection's read deadline after the payload is read, and
  only then does the watcher listen for the end. The channel may set a progress deadline for the payload (finding S06,
  30 s); if it stayed, every transcription that computes longer and every waiting request would end after 30 s, although
  the neighbor is still waiting for the answer. If the recording did not arrive completely, the neighbor is already gone:
  the context ends at once, without a watcher, because the channel itself is still reading on the connection then.
- If the transcription machine refuses, the neighbor transcribes locally and the note names the refusal ("transcription
  machine … refused (…) – transcribed locally") instead of reporting "unreachable".
- **No setting for who may transcribe.** Every paired neighbor may, as before. Reasons: pairing already means full trust
  (a neighbor types and clicks during a visit); what made transcription dangerous by itself was the missing limit, not
  the access. A setting would need "all" as the default so that `dictation.server` keeps working on the other machines,
  and would then change nothing for anyone. Unlike with the microphone (`dictation.lend_mic`), the neighbor learns
  nothing about this machine through the transcription.

### Incoming files

- Checking and reserving a file are one step under one lock (`reserveDisk`, `diskMu`): the free space has to be enough for
  the new file **and the rest of all running transfers**; DiskReserve (1 GiB) stays free.
- Only what a transfer **will still write** stays reserved (announced length minus what is written, `countingWriter`).
  What is already in the file, the free space subtracts by itself; otherwise an almost finished large file would turn away
  every further one.
- A neighbor sends at most **four files at once** (`MaxFilesPerPeer`). seamwalk itself sends one after the other
  (`send`, interface); four leave room for two commands side by side.
- The announced length is reserved even if no data flows yet. A neighbor can thus reserve up to 4 × 16 GiB and deny files
  to other neighbors while its transfers are open. That stays: a paired neighbor can also really send the same amount, and
  the files would then stay; a reservation disappears with the connection. The message names the reserved space.

## Rejected

- **Waiting transcriptions without a limit, only one running**: holds up to 19 MiB of recording in memory per waiting
  request and lets one neighbor make the queue arbitrarily long for all the others.
- **Context of the connection for all requests** (in the channel, not only for transcription): the channel can listen for
  the end of the connection only after the payload, and handlers like the clipboard start programs with the context.
  Transcription is the only request that computes for long; it asks for the context explicitly.
- **Reserving the whole announced length until the file is finished**: simpler, but turns away files that there is room
  for as long as a large transfer runs.
- **Setting `dictation.lend_transcription`**: see above.
- **A queue without a limit per neighbor**: a neighbor takes all places with silent requests, the others get the refusal
  although nothing is running.
- **Reserving only when data flows**: then every file checks again for itself, and simultaneous files fill the disk past
  the reserve (finding S08 itself).

## Check

`TestTranscribeRunsOneAtATimeWithShortQueue`, `TestSilentRequestsOfOneNeighbourLeaveQueueForOthers`,
`TestTranscribeEndsWhenNeighbourHangsUp`, `TestRefusedRemoteTranscriptionIsNamedInNote`,
`TestConcurrentFilesShareDiskReserve`, `TestFilesPerPeerAreLimited`, `TestDiskReservationCountsOnlyUnwrittenBytes`
in `internal/node/node_test.go`, `TestUntilHangupOutlastsReadDeadline` and
`TestUntilHangupEndsAtOnceOnTruncatedBody` in `internal/channel/channel_test.go`;
ledger rows `transcription-limit` and `file-space` with mutations in `verify/edits/`.
