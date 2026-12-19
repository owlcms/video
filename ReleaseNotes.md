**Change log**

- 3.2.0: Cameras in a browser, restarting Replays no longer disconnects viewers, FFmpeg 9.1
  - Works with FFmpeg 9.1, which control panel 3.12.0 installs. Cameras that use a GPU encoder (NVIDIA, AMD, Intel, VAAPI) failed to start with recent FFmpeg versions, because the `-thread_queue_size` option in `ffmpeg.toml` is no longer accepted before an input. If you use your own configuration directory with `--configDir`, delete its `ffmpeg.toml` and run Video once with `--extractConfig` to create the new one.
  - On Windows, the GPU is detected again on computers that no longer have the `wmic` command, which recent Windows versions remove. Cameras fell back to software encoding on these computers.
  - Cameras can be watched live in a web browser, an OBS Browser Source or a Tracker page at `/camera/<short ID>`, with no UDP destination to configure and nothing to install on the viewer. The raw MPEG-TS stream is at `/api/cameras/stream/<short ID>` and a list of the cameras at `/api/cameras/live`. It is off by default: turn on the **Serve cameras to browsers** checkbox on the Configuration tab, next to **Restart Streams** (`httpBridge` in `[cameras]`) and use **Restart Streams**. It needs unicast mode. While no access token exists, anyone who can reach the Video server can watch; once one exists, the cameras need it like the replays. See the README.
  - The access tokens are now Video access tokens: any valid token opens the replays page, the replay videos and the cameras served to browsers, and the same rule applies to all of them (open while there is no token, protected once one exists). **Require an access token** and **Access Tokens...** are on the Replays tab and on the Configuration tab. Camera addresses take the token as `?token=TOKEN` (or a Bearer header), and the page passes it on to its own video request.
  - Tokens can be copied at any time. Each row of **Access Tokens...** copies its token, or an address with it: the replays page for a browser or Tracker, the OBS replay address, the public sign-in address when `publicUrl` is set, and each camera served to browsers. The token is kept encrypted, with its key in `~/.owlcms/video-access.aes`, and never displayed. Tokens made by an earlier version still work, but must be regenerated once to be copied.
  - On the Configuration tab, a copy icon in each camera row copies its browser address while access is open; once tokens are in use, it opens **Access Tokens...**, where the camera button of a token's row copies the address with that token.
  - A short ID you edit can only contain letters, digits, `-` and `_`, and the Cameras configuration refuses a short ID that another camera already uses. A short ID repeated in the configuration is renamed with a suffix (`C1`, `C1-2`, `C1-3`) when it is loaded, and logged.
  - **Restart Replays** no longer stops the web server, so browsers watching a camera or the replays stay connected. The web server now stops only when Video quits.
  - With several unicast destinations, the MPEG-TS muxer options (`resend_headers`, `initial_discontinuity`) were silently ignored by FFmpeg; they are now applied to every destination.

- 3.1.0-rc01: Replays access tokens, latest-clip endpoint, unicast fixes
  - Replays can be protected with named, individually revocable 21-day viewer
    tokens managed from **Replays > Access Tokens...**. Browser sign-in,
    token-bearing replay URLs and HTTPS reverse proxies are supported. With no
    tokens configured, Replays remains open as before.
  - Every refused replay request is logged with the client address, the path
    and the reason (no token, token not recognized, token expired, malformed
    credentials, invalid session cookie, blocked after repeated failures). The
    token is never logged. Repeats of the same refusal from the same address
    are summarised once a minute.
  - `/replay/N` returns the latest finished clip for camera N, read from the
    replays folder as on the replays page, including after a restart. It no
    longer waits up to 45 seconds for a clip being recorded or trimmed, and no
    longer cuts off a download when the next recording starts.
  - Stopping Video with Ctrl-C or SIGTERM no longer crashes with "The GLFW
    library is not initialized".
  - On Windows, the local `127.0.0.1` unicast destination was wrongly reported as unreachable and unchecked at startup. The local destination is no longer checked and always stays enabled, since it feeds local preview and Replays.
  - On Windows, a remote unicast destination whose machine is up is no longer disabled just because nothing listens on the TCP port used for the reachability check.
  - **Replays > Use Streams from Cameras Server** now detects when the Cameras machine is not sending to the Replays machine. The Cameras machine's own `127.0.0.1` destination was mistaken for the Replays machine, so a missing destination was never reported. The message names the address to add on the Cameras machine, or says that it is present but unchecked. **Select Cameras** applies the same check when it fetches from the saved Cameras machine.
  - The Cameras machine address defaults to port 8091 when none is given. The example address previously suggested port 8090, which is not used by Video.

- 3.0.2: Camera detection and Replays camera selection UI improvements
  - On macOS, built-in cameras are now correctly hidden unless **Cameras > Include Internal Cameras** (`includeAll`) is on.
  - **Replays > Select Cameras** offers every enabled camera.
  - The Configuration tab shows the detected sources as soon as the scan finishes
  - Detected Sources lists the Name column first, and shows "No Sources Detected" when there are none.
  - The Configuration tab layout is updated when a rescan adds or removes sources. The RTSP Sources section could previously overlap the detected sources.
  - Fixed "Error in Fyne call thread" warnings when an unreachable RTSP camera is retried in the background, and when the program is stopped with Ctrl-C or from the Control Panel. Camera streams and the Replays services are now always shut down in that case.
  - An enabled RTSP camera that cannot be reached is retried until it comes back with an exponential backoff to 16 seconds between retries. It previously gave up after 3 retries. USB cameras are not retried.
  - The Monitoring tab shows camera names without the `[uid:...]` suffix.
  - The startup check of the camera streams is now called the "replay sampling test" in messages and logs.
  - New `--simulate` option for demonstrations without working cameras: built-in cameras are hidden, no streams are started, and each lift creates empty replay files that appear in the replay list like real ones.

- 3.0.1: macOS changes for camera permissions when running without a terminal

- 3.0.0: First release of OWLCMS Video, the successor to the separate Cameras and Replays programs.
  - Cameras and Replays are now a single program with one installation and one configuration directory.
  - The **Modules** menu selects which tabs are shown; `--cameras`, `--replays`, `--no-cameras` and `--no-replays` do the same from the command line.
  - Configuration is a single directory holding `cameras.toml`, `replays.toml` and `ffmpeg.toml`, selected with `--configDir` and created with `--extractConfig`.
  - Replays reads the camera inventory from the shared `cameras.toml` when both modules run on the same machine, and fetches it over HTTP from Cameras' `/api/cameras/config` endpoint when Cameras runs on a separate machine.
  - The web endpoints are unchanged, so existing OBS browser sources keep working.
  - On macOS checks for a homebrew-installed version of ffmpeg before the system path.

Earlier history is in the [owlcms/replays](https://github.com/owlcms/replays) repository, which is no longer maintained.
