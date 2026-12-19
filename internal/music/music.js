// Fixed script, fed to `osascript -l JavaScript -` on stdin. Values arrive only
// as argv, never as script text. Prints one JSON object.
function run(argv) {
  const M = Application("Music");
  const fail = (code, message) => JSON.stringify({ ok: false, error_code: code, message: message });
  const done = (data) => JSON.stringify({ ok: true, data: data });
  const verb = argv[0];

  // Never launch Music as a side effect.
  if (verb !== "open" && !M.running()) return fail("not_running", "Music is not running");

  const byID = (collection, id) => collection.whose({ persistentID: id })();

  switch (verb) {
    case "status": {
      const o = { state: M.playerState(), volume: M.soundVolume(), position: 0, track: null, playlist: null };
      try {
        const t = M.currentTrack;
        o.track = { id: t.persistentID(), name: t.name(), artist: t.artist(), album: t.album(), duration: t.duration() };
        o.position = M.playerPosition() || 0;
      } catch (e) {} // no current track when stopped
      try {
        const p = M.currentPlaylist;
        o.playlist = { id: p.persistentID(), name: p.name() };
      } catch (e) {}
      try {
        o.shuffle = M.shuffleEnabled();
        o.shuffle_mode = M.shuffleMode();
        o.repeat = M.songRepeat();
      } catch (e) {}
      return done(o);
    }
    case "open": M.launch(); return done(null);
    case "play": M.play(); return done(null);
    case "pause": M.pause(); return done(null);
    case "clear": M.stop(); return done(null); // stops playback and unloads the track
    case "toggle": M.playpause(); return done(null);
    case "fade_out": {
      // Steps the volume down in a straight line, then stops like "clear". It
      // never puts the volume back: the bridge owns that. Steps are timed from
      // the start, so slow Apple events do not stretch the fade.
      const seconds = Number(argv[1]);
      const from = M.soundVolume();
      const steps = Math.max(1, Math.min(Math.round(seconds * 10), from));
      const t0 = Date.now();
      for (let i = 1; i <= steps; i++) {
        const wait = t0 + (i * seconds * 1000) / steps - Date.now();
        if (wait > 0) delay(wait / 1000);
        M.soundVolume = Math.round((from * (steps - i)) / steps);
      }
      M.soundVolume = 0;
      M.stop();
      return done(null);
    }
    case "next": M.nextTrack(); return done(null);
    case "previous":
      // Further into a song, previousTrack only restarts it. Rewind first, so
      // one call goes to the song before. Stopped, there is nothing to rewind.
      try { M.playerPosition = 0; } catch (e) {}
      M.previousTrack();
      return done(null);
    case "volume": M.soundVolume = Number(argv[1]); return done(null);
    case "shuffle": M.shuffleEnabled = argv[1] === "true"; return done(null);
    case "shuffle_mode": M.shuffleMode = argv[1]; return done(null);
    case "repeat": M.songRepeat = argv[1]; return done(null);
    case "seek": M.playerPosition = Number(argv[1]); return done(null);
    case "playlists": {
      const ids = M.userPlaylists.persistentID();
      const names = M.userPlaylists.name();
      return done(ids.map((id, i) => ({ id: id, name: names[i] })));
    }
    case "search": {
      const hits = M.libraryPlaylists[0].search({ for: argv[1] }) || [];
      return done(hits.slice(0, 25).map((t) => ({ id: t.persistentID(), name: t.name(), artist: t.artist(), album: t.album() })));
    }
    case "play_playlist": {
      const found = byID(M.playlists, argv[1]);
      if (found.length !== 1) return fail("not_found", "playlist not found");
      found[0].play();
      return done(null);
    }
    case "play_track": {
      const found = byID(M.libraryPlaylists[0].tracks, argv[1]);
      if (found.length !== 1) return fail("not_found", "track not found");
      // "once": play this song and then stop, instead of carrying on through the library.
      if (argv[2] === "once") found[0].play({ once: true });
      else found[0].play();
      return done(null);
    }
  }
  return fail("bad_command", "unknown command");
}
