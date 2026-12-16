## Showing the Replays in OBS

Getting correctly trimmed replays in OBS automatically is very difficult.  Since the replay application already does the trimming, it is useful to fetch the replays from there.

The replays application exposes a `replay` endpoint.  Accessing the URL `.../replay/1` will fetch the last replay captured on camera 1.  If you define a *media source* in OBS to open that URL, you can include a replay in any of your scenes.

`/replay/1` always returns the latest *finished* clip for camera 1, the same one shown on the replays page. It never waits for a clip being recorded or trimmed: while the next athlete is lifting, it still returns the previous clip, and it answers "not found" at once if camera 1 has no clip.

If Video access tokens are in use, create a separate token for OBS in
**Access Tokens...** and use the **OBS** button of its row, which copies
`http://<video-host>:8091/replay/1?token=<token>` as the media source URL.
Update the URL after regenerating the token. With no tokens configured, the
existing URL works unchanged. For the Tracker OBS plugins, enter the token in
their **Replays token** option instead. Token-bearing OBS settings should be
treated as passwords.

### 1. Defining the Replay Scene

You define a replay scene normally.  In this example, it is called `OwlcmsReplay`.  The scene will include a media source for playing the video.  In the following example, we define `owlcmsReplaySource`.   You need to replace `localhost` with the actual IP address of your replays server.

Note that some of the options have been unselected as they add to the delay of running the video.  For example, we removed the buffering, and unselected hardware decoding.

![OBS_replays](docs/img/OBS_replays.png)

### 2. Running the status monitor

In order for OBS to know when to switch to a replay, the machine that runs OBS needs to open a browser window on a special-purpose location.  We will configure an OBS plugin to look at window titles and react when a special value is shown.

To start the status monitoring window, go to Video Streaming and use the button at the bottom right.

![OBS_statusMonitor](docs/img/OBS_statusMonitor.png)

### 3. Showing the Replay

You will need to install the [Advanced Scene Switcher plugin](https://obsproject.com/forum/resources/advanced-scene-switcher.395/).  The installers are available at [this location](https://github.com/WarmUpTill/SceneSwitcher/releases).

Start the plugin from the Tools menu in OBS.  Create a new macro as follows. Make sure the blue `.*` item is selected, and that the text is `.*previous=DECISION_VISIBLE.*` This matches what appears in the monitor title when the decision lights are turned off (a 3-second delay) 

Then two actions are triggered.

1. Normally, the 3-second delay after the decisions become visible should give the replay capture program enough time to stop recording and trim the video.  In this example, we add an extra 2 seconds. If your replay computer is fast enough, you may shorten this or remove it.
2. The second step tells OBS to switch to the scene where the replay is shown. 

![OBS_switchToReplay](docs/img/OBS_switchToReplay.png)

### 4. Returning to the normal flow

OBS does not, on its own, have a way to detect that the replay media source has stopped playing. So we need a second macro to deal with this.

The macro detects the end of the `owlcmsDisplaySource` (top part).  It then switches to the scene you pick (could be the scoreboard, or the main camera, whatever you like.) 

![OBS_endOfReplay](docs/img/OBS_endOfReplay.png)

### 5. Multiple Replays

If you want to show multiple angles, you will have one "end replay" macro for each camera. "end replay 1" macro will switch to the scene that shows "replay 2".  If "replay 2" is the last camera, then that macro switches to the normal scene.

## Showing a live camera in OBS

A running camera can be shown in OBS without making the OBS machine a UDP destination. This must first be turned on (see *Watching cameras live in a browser* in the README): the **Serve cameras to browsers** checkbox on the Configuration tab, next to **Restart Streams**, then **Cameras > Restart Streams**.

1. In OBS, add a **Browser** source.
2. Set the URL to `http://<video-host>:8091/camera/C1`, copied with the icon in the **URL** column of the camera on the Configuration tab
3. Copy the address: while access is open, with the copy icon in the **URL** column of the Configuration tab; once access tokens are in use, with the camera button (**C1**, **C2**) of the OBS token's row in **Access Tokens...**.
4. Set the width and height to your canvas size (for example 1920 x 1080). The picture fills the source without being cropped or stretched, on a black background.

Nothing needs to be installed and the OBS machine needs no Internet access. If the camera is stopped or restarted, the source goes black and comes back by itself. While the cameras need no token, anyone who can reach the Video server can watch them, so use it on a trusted network. If the source shows nothing and `video.log` mentions a refused camera request, the token in the address was regenerated, revoked or has expired: copy the address again from its row in **Access Tokens...**.
