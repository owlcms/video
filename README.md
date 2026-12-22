# OWLCMS Video

OWLCMS Video is a single application that captures the competition cameras and produces automatic jury replays for owlcms.

It replaces the two separate programs that were previously published from the [owlcms/replays](https://github.com/owlcms/replays) repository. That repository is no longer maintained.

## Modules

The application hosts two modules, shown as tabs. Either can be hidden from the **Modules** menu or from the command line.

- **Cameras** — discovers the connected capture devices, encodes each one, and publishes the streams. The Monitoring tab shows the live state of every stream; the Configuration tab manages the device and encoder settings.
- **Replays** — records the streams published by the Cameras module and, using the clock and decision information sent by owlcms, produces trimmed replay videos that the jury watches in a web browser.

Running both modules in one process is the normal setup: Replays reads the camera inventory directly from the shared configuration. The modules can also run on separate machines, in which case Replays fetches the camera list over HTTP from the machine running Cameras.  You can select which modules run from the `Modules` menu if you need a split setup.

As an additional benefit, this creates a full video archive of all the lifts in the competition, organized by session and labelled with the athlete, time of day, lift type and attempt number.

## Supported platforms

- Windows 10/11 on a recent laptop (a good GPU is required for multiple cameras)
- macOS (Apple Silicon and Intel)
- Linux, including Raspberry Pi 5 / Raspberry Pi 500 with an SSD or a large-enough SD card

## Installation and use

Install and update OWLCMS Video from the OWLCMS Control Panel.

Detailed instructions: https://jflamy.github.io/owlcms4/#/060-Refereeing/030-JuryReplays

## Configuration

All three configuration files live in a single directory, selected with `--configDir` (default `./video_config`):

| File | Owner | Contents |
| --- | --- | --- |
| `cameras.toml` | Cameras | the camera inventory and the streams it publishes |
| `replays.toml` | Replays | which cameras are used, in what order, and the owlcms connection |
| `ffmpeg.toml` | Cameras | encoder and capture settings |

Run with `--extractConfig` to create the files with their default contents.

### Video access tokens

The access tokens protect everything Video serves: the replays page, the replay
videos for OBS, and the cameras shown in browsers. There is one kind of token,
and any valid token opens all of it. While there is no token, all of it is open
to anyone who can reach the server; once one exists, all of it needs a token.

**Require an access token** and **Access Tokens...** are on the Monitoring tab and
on the Configuration tab; both places show the same setting. **Access Tokens...**
(also in the **Replays** menu) lists the tokens, one row each, and ends with an
empty row for the next one: type a name (a broadcaster, OBS, Tracker) and click
**Add**. Ticking **Require an access token** opens that dialog, and access starts
needing a token as soon as the first one is added. Tokens expire after 21 days.

Each row has copy buttons, usable at any time, that copy that token or an
address with it: **Token** (for the Tracker plugins' token option), **Replays** (the
replays page, for a browser or a Tracker page, `http://<video-host>:8091/?token=TOKEN`), **OBS**
(the latest replay of camera 1, `.../replay/1?token=TOKEN`; change the number
for another camera), **Public** when `publicUrl` is set, and one button per camera
served to browsers (**C1**, **C2**: `.../camera/C1?token=TOKEN`). The button of a
row always copies that row's token, so give each holder their own token. The
token value is kept encrypted, so it can be copied again later; the dialog never
displays it. Tokens made by an earlier version kept only a hash: they still work,
but show *regenerate to copy* until they are regenerated once. Distribute tokens
and their links securely.

Revoking or regenerating one token invalidates that holder's future requests
and browser sessions without affecting the other tokens. A download or
WebSocket already open is not interrupted. Revoking the last token opens
the replays and the cameras to everyone again; the confirmation warns about
this. Expired tokens remain in the list and do not reopen access: when every
token has expired nobody can view anything, and **Access Tokens...** turns red;
regenerate a token or open access. Unticking **Require an access token** deletes
all tokens and makes everything accessible without credentials.

Broadcasters may open the Replays page and enter their token in the sign-in
form, or follow `https://a.replays.example.org/?token=TOKEN`. The link signs
the browser in and removes the token from the address bar. Players and scripts
may use `?token=TOKEN` on each replay URL or an `Authorization: Bearer TOKEN`
header. Treat token-bearing links like passwords: they may be stored in
browser history, player settings or other logs.
See the [broadcaster guide](docs/replay-broadcaster.md) for a handout.

Video stores token hashes and its session signing key in `video-access.json`.
With the Control Panel, this is in the `owlcms-video` installation directory,
above the version folders. A standalone launch stores it in `--configDir`;
`VIDEO_SECURITYDIR` overrides the location. The file is owner-only on Unix.
On Windows, protect the installation directory with an appropriate ACL; a
standalone directory shared with other users does not protect the token file.

For external access, use HTTPS through a trusted reverse proxy rather than
forwarding Video's port directly. With one Video laptop per platform:

1. Give each platform a DNS name pointing to the router's external address
   (a CNAME to its dynamic DNS name works). Forward ports 80 and 443 to Caddy,
   not Video's port 8091.
2. In each laptop's `replays.toml`, set `trustedProxies` to Caddy's LAN address
   (or `127.0.0.1` if Caddy is local) and `publicUrl` to that platform's public
   HTTPS origin. Only trust a proxy under your control; do not trust the router
   or the entire LAN.
3. Configure Caddy with one site per platform:

   ```caddyfile
   a.replays.example.org {
       respond /api/cameras/config 404
       reverse_proxy 192.168.1.50:8091
   }
   b.replays.example.org {
       respond /api/cameras/config 404
       reverse_proxy 192.168.1.51:8091
   }
   ```

Caddy obtains and renews certificates and proxies WebSockets. The connection
from Caddy to Video is plain HTTP, so the LAN and connected hosts must be
trusted. The Cameras configuration endpoint remains unprotected on that LAN
and may contain camera credentials; Caddy blocks it externally.

Do not enable request access logs containing token-bearing URLs or credentials.
Caddy does not enable access logs by default. If access logging is enabled,
filter `request>uri`, `request>headers>Referer`, `request>headers>Cookie` and
`request>headers>Authorization` out of the logs, and verify the resulting log
with a test token before distributing real tokens.

### Watching cameras live in a browser

Cameras can also be watched live from a web browser, an OBS *Browser Source* or a Tracker page, without adding the viewer's machine as a UDP destination and without installing anything on it. The viewer needs no Internet access.

This is off by default. To turn it on:

1. Use unicast mode (the default). It is not available in multicast mode.
2. Tick the **Serve cameras to browsers** checkbox on the Configuration tab, next to **Restart Streams**, or set `httpBridge = true` in the `[cameras]` section of `cameras.toml`.
3. Choose **Cameras > Restart Streams**. The setting is read when the streams start.

Each running camera is then available at its **short ID**, the name shown in the Cameras configuration (`C1`, `R1`, ...). Matching is not case sensitive. Use the address of the machine running Video and the port of `replays.toml` (8091 unless you changed it):

| Address | Use |
| --- | --- |
| `http://<video-host>:8091/camera/C1` | The picture, filling the page on a black background, with no controls. Paste it in an OBS Browser Source or an `iframe`. |
| `http://<video-host>:8091/api/cameras/stream/C1` | The raw MPEG-TS video, for `ffplay`, VLC or FFmpeg. |
| `http://<video-host>:8091/api/cameras/live` | A JSON list of the cameras (short ID, name, output port, codec, resolution, state, viewer count, loss counters) so that a program can match names and replay camera numbers to short IDs. |

On the Configuration tab, the copy icon in the **URL** column of each camera copies its browser address. It uses the applied short ID, so apply an edited short ID before copying. The page can be opened before the camera is running: it shows black and starts by itself. It also reconnects by itself after a stop or a network problem, and catches up if the browser fell behind.

**Short IDs.** A short ID must be unique and, when you edit it, can only contain letters, digits, `-` and `_`. When Video loads the configuration, a short ID that repeats an earlier one (ignoring case) is given a suffix: a second `C1` becomes `C1-2`, a third `C1-3`. The first camera keeps its name, and the copy icons use the final names. The Cameras configuration refuses to save a short ID that another camera already uses. Changing a short ID or an output port applies when that source is stopped and started again; whoever was reading the old address then gets `404`.

**Who can watch.** The cameras use the Video access tokens (see *Video access tokens*). While there is none, anyone who can reach the Video server can watch the cameras: use that only on a trusted network, and do not forward the port to the Internet. Once a token exists, every camera address needs one, as `?token=TOKEN` on the address (`http://<video-host>:8091/camera/C1?token=TOKEN`) or an `Authorization: Bearer TOKEN` header; a browser signed in to the replays page is accepted too. The page passes its token on to its own video request, so it works in an OBS Browser Source or a Tracker `iframe` without a sign-in cookie.

**Copying a camera address.** While access is open, the copy icon in the **URL** column copies the plain address. Once access tokens are in use, an address must carry the token of whoever will use it, so the icon opens **Access Tokens...**: the camera button of a token's row copies the address with that token.

**Bandwidth.** Each viewer costs one stream of network bandwidth: about 4 Mb/s with the software encoder, 8 Mb/s with a hardware encoder, and whatever the camera sends when its H.264 is copied (this can be more than 8 Mb/s). Five viewers of one camera take about 20 Mb/s with the software encoder and 40 Mb/s with a hardware one. At most 16 viewers can watch one camera. Capture, Preview, replay recording and the existing UDP receivers are not affected by the number of viewers, or by a stalled one.

**Browsers and codecs.** H.264 is supported. A camera that sends HEVC still streams to the existing receivers, but most browsers cannot play it. The browser needs Media Source Extensions with H.264 decoding; this is normal for Chrome, Edge, Firefox and Safari. Some embedded browsers (such as the preview of a code editor) cannot decode H.264 and stay black.

**Turning it off.** Clear the checkbox (or set `httpBridge = false`) and choose **Restart Streams**.

## Command line

```
--configDir <dir>   directory holding cameras.toml, replays.toml and ffmpeg.toml
--extractConfig     create the missing configuration files and exit
--cameras           force the Cameras module visible for this launch
--replays           force the Replays module visible for this launch
--no-cameras        force the Cameras module hidden for this launch
--no-replays        force the Replays module hidden for this launch
--all               include every camera source, including raw formats
--startport <n>     first port used for multicast allocation
--simulate          simulate captures: Cameras hides built-in cameras and does not start streams; Replays writes empty replay files instead of recording
```

These switches temporarily override the module selection saved by the **Modules** menu; they do not change it. Changes made from the **Modules** menu are saved for future launches.

## Equipment setup

The application is designed to run on the jury laptop. Typical setups:

- A dedicated good-quality USB webcam connected with an active USB cable, to account for the distance.
- A regular camera with an HDMI output connected through an HDMI-to-USB capture adapter. If the camera also feeds the stream, a splitter or a pass-through adapter is used.
- Professional SDI feeds from the cameras. The SDI-to-USB conversion takes place in the video control room and the jury reaches the replays with a browser. Several instances can run on a single computer if needed.

## Building

```bash
go build -o video .
```

See [DEVNOTES.md](DEVNOTES.md) for the development workflow.
