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
| Antigravity CLI | The standalone terminal (1.6.4) read a file, wrote a Python program and ran it with DeepSeek. The phone path verified its reply and cached token counts. | Read-only in gateway mode. The client disables the shared CLI server in this mode. Closing one of four terminals removed exactly that row. Resuming created a fresh binding. |
| Antigravity Desktop | The app (2.43.1) used DeepSeek through its Enterprise Gateway. Tested local and Remote turns in the same native project, Remote creation, a Python edit and run, and model switches in both directions. | Verified file approval and denial, upload and download with a second cache hit, stale decision rejection, stop and usage per message. A pending approval survived a Filo upgrade and the phone path declined it. With just the sign-in screen and no models, creation stayed unavailable. |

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
4. For Antigravity, start the original client with a usable model. With a
   compatible provider, follow Google's [Enterprise Gateway setup](https://docs.cloud.google.com/gemini/enterprise/docs/ai-developer-tools/connect-enterprise-gateway).
   Check the native picker and complete a real turn. Setting only the CLI's
   Gemini endpoint did not configure the Desktop app in this test. Filo
   does not install a gateway, change the provider or copy credentials.
5. Open a disposable project in the app. Send locally and match the same
   session and directory in Remote. Switch models for the next input, check
   the actual response and revisit the previous message's model and usage.
   To check a denial, request a single read of `FILO_INTEROP_DECLINE.txt`
   in the project where read approval is required. Use the Android decline
   flags from step 3 with `FILO_TEST_NATIVE_SOURCE=antigravity-desktop`.
   Check that the request clears both in the original window and in Remote.
6. In a project with a fixture named `filo-probe.csv` whose exact contents
   are `answer\n42` (two lines, no final newline), request a Markdown link
   from the model. Run the Android test with `FILO_TEST_NATIVE_DOWNLOAD=1`
   and `FILO_TEST_NATIVE_DOWNLOAD_ROLE=assistant`. It checks the bytes, size,
   progress and a cache hit without another transfer. The default role is
   `user` for sessions that started from a file upload.
