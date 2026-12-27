# Linux Remote verification

These are observed results on a Debian 13 x86-64 VM, collected during the
December 2026 port. The [source contract](session-providers.md) describes
the complete action surface. Recheck the installed build and each local
account before expanding the table. Each check applies to the specific native build and provider tested.

## How to read the results

* **Coding** requires a real native response or tool result verified against
  a disposable workspace. A list of models or a successful socket connection
  alone does not qualify.
* **Phone path** means the Android production client and encrypted Filo API
  against a running guest app. The Android harness ran under Robolectric API
  35 for these cases. These checks do not exercise battery management on a
  physical handset.
* The temporary backend used DeepSeek for compatible local tests. No provider
  keys or API redirects are part of the installer. The user's own model,
  native permissions and account eligibility still apply.

| Native client | Coding and sessions | Other evidence and limits |
| --- | --- | --- |
| Agora Desktop | A new chat with a selected system prompt generated the expected answer. Changing the prompt changed the next answer. | Phone path verified draft token estimates before first send, saved prompt inheritance, reset, tool selection, name and selected-branch fork. A pending interaction reached the notification reader without opening the chat. |
| Codex Desktop | Opened from the desktop menu and completed a real task through the attached runtime. | Native rename, phone approval and clearance, completed Compact, interrupted Compact and reread of both states. A Filo upgrade preserved the running app. |
| Codex CLI | The native terminal remained the owner of the test conversation. A real tool task completed. | Verified live terminal discovery and stable ownership after repeated reads. CLI connections never create threads. |
| Claude Desktop | The installed Code app in a Linux managed-gateway profile resumed an existing session. It edited a Python file and ran the independent check. | Read model usage, renamed and restored the title, changed effort and stopped an active turn. Permission checks below. Chat and Cowork are outside this adapter. |
| Claude Code | A registered terminal received Remote input, made a tool call and returned its result. | Allow once, deny in a separate turn, and stop. Verify decisions in the original terminal. |
| OpenCode Desktop | The original app edited a Python file, ran it and returned the expected value. | File upload and download, stop, settings, rename and Compact. An empty draft vanished from the list and a real conversation named New Chat remained visible. |
| OpenCode CLI | The active TUI completed the same file task. Inactive histories did not appear. | Verified the live model context count, file exchange, stop and Compact. The Windows elevated-terminal adapter is specific to Windows. |
| DeepSeek Harness | The native controller edited a file and executed the test. An independent check confirmed the result. | Upload, download, context pressure, stop, Compact, approve and deny writes and answer a question. Background discovery still found the prompt when the foreground reader expired. The separate Windows service is a different installation scope. |
| Antigravity CLI | A standalone terminal read a file and replied using a Gemini-compatible DeepSeek endpoint. Its follow-up and current token count reached Remote. | Observation only in this configuration. Closing one of four terminals removed exactly that row. A resumed terminal got a new binding. Input and approvals need the signed-in native hub. |
| Antigravity Desktop | **Blocked at Google sign-in** on 2.43.1. No coding result. | The local hub was reachable with zero chats and no usable model list. The same custom endpoint gave a real CLI reply but received no Desktop generation request. Creation failed without leaving an empty row. |

## Reproduce the important boundaries

1. Install in a dedicated user session. Follow [Linux setup](linux-installer.md).
   Save the selection, local address and a private fingerprint of the pairing
   material. Repeat setup and upgrade twice. Compare all three without
   printing pairing material. Exercise repair, stop, start, interruption
   recovery, removal with settings retained, reinstall and complete removal.
2. Launch each installed application normally. Start an independent native
   conversation in a disposable directory with a tiny program and a separate
   check. Ask it to edit, run and report. Compare the original window, file,
   test output, Remote history and state after a reconnect. Never infer a CLI
   owner from a saved transcript.
3. For Claude Desktop select manual approval in Code. Ask for `python3 -V`
   and use **Allow once** on the exact request. Repeat, then deny. In a third
   attempt decide locally and confirm the pending card disappears and the
   original request can no longer be answered. To exercise the Android
   opt-in decline test, include `FILO_INTEROP_DECLINE` in that disposable
   prompt. Set `FILO_TEST_NATIVE_SOURCE=claude-desktop`,
   `FILO_TEST_NATIVE_DISPOSABLE=1` and `FILO_TEST_NATIVE_DECLINE=1` along
   with the selected session and private loopback interop file for
   `FiloNativeClientLiveTest`. The test refuses a different command.
4. For Antigravity, compare the original app's sign-in state and usable model
   picker before testing generation. Google documents [custom endpoints for
   CLI](https://antigravity.google/docs/plans/) and [the separate Desktop
   API key prerequisites](https://antigravity.google/docs/models/). After
   changing login state, refresh the source. Require a real task, approval
   and follow-up in the original app before counting Desktop as passed.
