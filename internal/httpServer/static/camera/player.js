// Clean live player for one camera. The page shows only the picture: black while
// connecting or disconnected, no controls, no text. Problems go to the console.
(function () {
  'use strict';

  var video = document.getElementById('camera');
  var streamUrl = document.body.getAttribute('data-stream');

  // Retry delays after a failure, in seconds; reset once playback resumes.
  var BACKOFF = [1, 2, 4, 8, 10];
  // The picture is declared stalled when the clock has not advanced for this long.
  var STALL_MS = 6000;
  var WATCHDOG_MS = 1000;
  // Beyond this delay behind the live edge, jump forward (page was throttled).
  var MAX_BEHIND_S = 4;

  var player = null;
  var retryTimer = null;
  var watchdog = null;
  var attempt = 0;
  var lastTime = -1;
  var lastAdvance = 0;
  var torndown = false;

  function show(visible) {
    video.style.visibility = visible ? 'visible' : 'hidden';
  }

  function destroyPlayer() {
    if (!player) {
      return;
    }
    var old = player;
    player = null;
    try {
      old.pause();
      old.unload();
      old.detachMediaElement();
      old.destroy();
    } catch (e) {
      console.warn('camera: error while destroying the player', e);
    }
  }

  function scheduleRetry(reason) {
    if (torndown || retryTimer !== null) {
      return;
    }
    console.warn('camera: ' + reason);
    show(false);
    destroyPlayer();
    var delay = BACKOFF[Math.min(attempt, BACKOFF.length - 1)];
    attempt++;
    retryTimer = setTimeout(function () {
      retryTimer = null;
      start();
    }, delay * 1000);
  }

  function start() {
    if (torndown || player) {
      return;
    }
    if (!window.mpegts || !mpegts.getFeatureList().mseLivePlayback) {
      console.error('camera: this browser cannot play live MPEG-TS (Media Source Extensions missing)');
      return;
    }
    player = mpegts.createPlayer({
      type: 'mpegts',
      isLive: true,
      hasAudio: false,
      hasVideo: true,
      url: streamUrl
    }, {
      enableWorker: false,
      lazyLoad: false,
      // Keep memory bounded over a many-hour session.
      autoCleanupSourceBuffer: true,
      autoCleanupMaxBackwardDuration: 10,
      autoCleanupMinBackwardDuration: 5,
      // The delay must not accumulate after stalls: chase the live edge with
      // generous thresholds (seconds).
      liveBufferLatencyChasing: true,
      liveBufferLatencyMaxLatency: 3,
      liveBufferLatencyMinRemain: 1.5
    });
    player.on(mpegts.Events.ERROR, function (type, detail) {
      scheduleRetry('player error ' + type + ' ' + detail);
    });
    player.on(mpegts.Events.LOADING_COMPLETE, function () {
      scheduleRetry('stream ended');
    });
    lastTime = -1;
    lastAdvance = Date.now();
    player.attachMediaElement(video);
    player.load();
    var started = player.play();
    if (started && started.catch) {
      started.catch(function (e) {
        console.warn('camera: autoplay was refused', e);
      });
    }
  }

  // Supervises playback: the clock must advance, and must stay near the live edge.
  function check() {
    if (torndown || !player || retryTimer !== null) {
      return;
    }
    var now = Date.now();
    var time = video.currentTime;
    if (time !== lastTime) {
      lastTime = time;
      lastAdvance = now;
      if (video.readyState >= 2) {
        attempt = 0;
        show(true);
      }
    } else if (now - lastAdvance > STALL_MS) {
      scheduleRetry('no playback progress for ' + Math.round((now - lastAdvance) / 1000) + ' s');
      return;
    }
    var buffered = video.buffered;
    if (buffered.length > 0) {
      var end = buffered.end(buffered.length - 1);
      if (end - time > MAX_BEHIND_S) {
        video.currentTime = end - 0.5;
      }
    }
  }

  // Shows the picture as soon as the video element has a frame to display. The
  // watchdog also does this, but only once a second, only when the clock has
  // moved, and its timer may be slowed down in a page that is not in front.
  // Without this the page can stay black although the picture is available.
  // Counts as progress: the stall timer and the retry delay are reset.
  function revealIfReady() {
    if (torndown || !player || retryTimer !== null) {
      return;
    }
    if (video.readyState >= 2) {
      lastTime = video.currentTime;
      lastAdvance = Date.now();
      attempt = 0;
      show(true);
    }
  }

  // A hidden page may have been throttled; return to the live edge.
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden) {
      check();
    }
  });
  // loadeddata: the first frame after (re)connecting, even if playback has not
  // started (autoplay held back). playing: playback starts or resumes.
  video.addEventListener('loadeddata', revealIfReady);
  video.addEventListener('playing', revealIfReady);

  function teardown() {
    torndown = true;
    if (retryTimer !== null) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
    clearInterval(watchdog);
    destroyPlayer();
  }
  window.addEventListener('pagehide', teardown);

  show(false);
  watchdog = setInterval(check, WATCHDOG_MS);
  start();
})();
