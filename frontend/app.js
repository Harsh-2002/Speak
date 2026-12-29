(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const DB_NAME = "asr-history";
  const DB_VERSION = 1;
  const STORE = "entries";
  const MAX_UPLOAD = 64 * 1024 * 1024;
  const MAX_RECORD_MS = 10 * 60 * 1000;
  const speech = JSON.parse(document.body.dataset.speech || "{}");
  const liveModels = new Set(speech.liveModels || []);
  const COHERE_LANGUAGE_OPTIONS = [
    ["auto", "Auto"],
    ["en", "English"],
    ["fr", "French"],
    ["de", "German"],
    ["it", "Italian"],
    ["es", "Spanish"],
    ["pt", "Portuguese"],
    ["el", "Greek"],
    ["nl", "Dutch"],
    ["pl", "Polish"],
    ["zh", "Chinese"],
    ["ja", "Japanese"],
    ["ko", "Korean"],
    ["vi", "Vietnamese"],
    ["ar", "Arabic"],
  ];
  const MAYA_LANGUAGE_OPTIONS = [
    ["hinglish", "Hinglish", "Hindi + English speech; Roman Hinglish out. Uses a Hindi recognition hint; English words stay in English."],
    ["hi", "Hindi", "Hindi speech; Roman Hindi out. Uses a Hindi recognition hint; English words are transliterated."],
  ];
  const languageNames = typeof Intl.DisplayNames === "function" ? new Intl.DisplayNames(["en"], { type: "language" }) : null;
  const variantNames = {
    "ar-EG": "Arabic (Egyptian)", "ar-Levantine": "Arabic (Levantine)", "ar-Gulf": "Arabic (Gulf)",
    "ar-IQ": "Arabic (Iraqi)", "ar-MA": "Arabic (Moroccan)", "ar-DZ": "Arabic (Algerian)",
    "ar-TN": "Arabic (Tunisian)", "ar-LY": "Arabic (Libyan)", "ar-SD": "Arabic (Sudanese)",
    "ar-YE": "Arabic (Yemeni)", "ar-MR": "Arabic (Mauritanian)",
    "hi-Deva": "Hindi (Devanagari only)", "mr-Deva": "Marathi (Devanagari only)",
    "ja-Hira": "Japanese (Hiragana only)", "ja-Kana": "Japanese (Katakana only)",
    "ku-Kurmanji": "Kurdish (Kurmanji)", "ku-Sorani": "Kurdish (Sorani)",
    "no-Bokmål": "Norwegian (Bokmål)", "no-Nynorsk": "Norwegian (Nynorsk)",
    sr: "Serbian (Cyrillic)", sr_latn: "Serbian (Latin)",
    "uz-Latin-Russian": "Uzbek (Latin with Russian)", "zh-Hans": "Chinese (Simplified)",
    "zh-Hant": "Chinese (Traditional)", yue: "Cantonese",
  };
  const TINYASR_LANGUAGE_OPTIONS = (speech.tinyASRLanguages || []).map(code => {
    const name = variantNames[code] || languageNames?.of(code) || code;
    return [code, name];
  }).sort((a, b) => a[1].localeCompare(b[1], "en"));
  const LANGUAGE_OPTIONS_BY_MODEL = {
    cohere: COHERE_LANGUAGE_OPTIONS,
    maya: MAYA_LANGUAGE_OPTIONS,
    tinyasr: TINYASR_LANGUAGE_OPTIONS,
  };
  const THEME_OPTIONS = [
    ["system", "Automatic"],
    ["light", "Light"],
    ["dark", "Dark"],
  ];
  const MODEL_OPTIONS = [
    ["cohere", "Cohere Nano", "English and 13 other languages"],
    ["maya", "Maya", "Hindi and Hinglish"],
  ];
  if (TINYASR_LANGUAGE_OPTIONS.length) {
    MODEL_OPTIONS.push(["tinyasr", "TinyASR", `${TINYASR_LANGUAGE_OPTIONS.length} languages and variants`]);
  }
  const EMPTY_VARIANTS = [
    ["Speak.", "It becomes text."],
    ["Talk.", "It becomes notes."],
    ["Say it.", "Keep the words."],
    ["Record.", "Read it back."],
    ["Voice in.", "Plain text out."],
    ["Speak.", "It stays with you."],
    ["Talk.", "It becomes text."],
    ["Say it.", "It becomes text."],
  ];
  const ALLOWED_EXTENSIONS = [".webm", ".m4a", ".mp4", ".mp3", ".wav", ".ogg", ".flac"];

  const els = {
    app: $("app"),
    feed: $("feed"),
    banner: $("banner"),
    bannerText: $("banner-text"),
    bannerAction: $("banner-action"),
    searchbar: $("searchbar"),
    searchInput: $("search-input"),
    searchCount: $("search-count"),
    searchClose: $("search-close"),
    searchQuick: $("search-quick"),
    empty: $("empty"),
    emptyLead: $("empty-lead"),
    emptyFollow: $("empty-follow"),
    history: $("history"),
    entries: $("entries"),
    noResults: $("no-results"),
    composer: $("composer"),
    mic: $("mic"),
    micIcon: $("mic-icon"),
    statusMain: $("status-main"),
    statusSub: $("status-sub"),
    wave: $("wave"),
    pause: $("pause"),
    pauseIcon: $("pause-icon"),
    upload: $("upload"),
    settings: $("settings"),
    cancel: $("cancel"),
    progress: $("progress"),
    progressFill: $("progress-fill"),
    error: $("error"),
    errorText: $("error-text"),
    errorAction: $("error-action"),
    sheet: $("sheet"),
    sheetClose: $("sheet-close"),
    sheetBody: $("sheet-body"),
    sheetTabs: Array.from(document.querySelectorAll(".sheet-tab")),
    modelChips: $("model-chips"),
    langChips: $("lang-chips"),
    languageNote: $("language-note"),
    vad: $("vad"),
    themeChips: $("theme-chips"),
    searchOpen: $("search-open"),
    exportJson: $("export-json"),
    exportText: $("export-text"),
    importOpen: $("import-open"),
    clearOpen: $("clear-open"),
    storageNote: $("storage-note"),
    confirm: $("confirm"),
    confirmText: $("confirm-text"),
    confirmCancel: $("confirm-cancel"),
    confirmDelete: $("confirm-delete"),
    toast: $("toast"),
    toastText: $("toast-text"),
    toastAction: $("toast-action"),
    jumpLatest: $("jump-latest"),
    queueLive: $("queue-live"),
    file: $("file"),
    importFile: $("import-file"),
    live: $("live"),
  };

  let db = null;
  let dbFailed = false;
  let entries = [];
  let state = "idle";
  let recording = false;
  let finalizing = false;
  let interrupted = false;
  let limitHit = false;
  let recorder = null;
  let chunks = [];
  let stream = null;
  let startedAt = 0;
  let pausedAt = 0;
  let pausedTotal = 0;
  let timerId = 0;
  let maxTimer = 0;
  let audioCtx = null;
  let livePreview = null;
  let captureSettings = null;
  let analyser = null;
  let waveRaf = 0;
  let wakeLock = null;
  let transcribeXhr = null;
  let transcribeTimer = 0;
  let transcribeStart = 0;
  let queueTimer = 0;
  let queueJob = "";
  let queueState = "";
  let lastAttempt = null;
  let serviceOnline = null;
  let toastTimer = 0;
  let toastAction = null;
  let pendingDelete = null;
  let deleteTimer = 0;
  let query = "";
  let searching = false;
  let pinnedToLatest = true;
  let latestScrollUntil = 0;
  let settings = { model: "cohere", language: "auto", vad: true, theme: "system" };
  let languageByModel = { cohere: "auto", maya: "hi" };

  const newId = () => (crypto.randomUUID ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(16).slice(2)}`);

  function setUse(el, id) {
    if (el) el.setAttribute("href", id);
  }

  function icon(button, name) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "icon");
    svg.setAttribute("aria-hidden", "true");
    const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", name);
    svg.appendChild(use);
    button.appendChild(svg);
    return button;
  }

  function fmtDuration(ms) {
    const total = Math.max(0, Math.floor(ms / 1000));
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    if (h > 0) return `${h}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
    return `${m}:${String(s).padStart(2, "0")}`;
  }

  function fmtTime(iso) {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    return d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  }

  function dateKey(d) {
    return `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
  }

  function groupLabel(d) {
    const now = new Date();
    const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    const day = new Date(d.getFullYear(), d.getMonth(), d.getDate());
    const diff = Math.round((today - day) / 86400000);
    if (diff === 0) return "Today";
    if (diff === 1) return "Yesterday";
    if (d.getFullYear() === now.getFullYear()) {
      return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
    }
    return d.toLocaleDateString(undefined, { month: "long", year: "numeric" });
  }

  function setStatus(main, sub = "") {
    els.statusMain.textContent = main;
    els.statusSub.textContent = sub;
    els.statusSub.hidden = !sub;
  }

  function idleStatus() {
    if (serviceOnline === false) {
      setStatus(entries.length ? "Record another note" : "Tap to record", "Offline · transcription needs a connection.");
      return;
    }
    setStatus(entries.length ? "Record another note" : "Tap to record");
  }

  function setState(next) {
    state = next;
    document.body.dataset.state = next;
    const busy = next === "transcribing" || next === "uploading" || next === "finalizing";
    const active = next === "recording" || next === "paused";

    els.mic.setAttribute("aria-disabled", String(!active && next !== "idle"));
    els.mic.setAttribute("aria-pressed", active ? "true" : "false");
    els.mic.setAttribute("aria-label", active ? "Stop recording" : busy ? "Transcribing" : "Start recording");
    setUse(els.micIcon, active ? "#i-stop" : "#i-mic");
    els.pause.hidden = !active;
    els.cancel.hidden = !busy;
    els.progress.hidden = !(next === "uploading" || next === "transcribing");
    els.wave.hidden = !active;

    if (next === "checking") setStatus("Checking availability…");
    else if (next === "preparing") setStatus("Checking audio…");
    else if (next === "permission") setStatus("Waiting for microphone", "Allow access in your browser.");
    else if (next === "recording") {
      els.pause.setAttribute("aria-label", "Pause recording");
      setUse(els.pauseIcon, "#i-pause");
      setStatus(fmtDuration(elapsedMs()), "Recording · tap to stop");
    } else if (next === "paused") {
      els.pause.setAttribute("aria-label", "Resume recording");
      setUse(els.pauseIcon, "#i-play");
      setStatus(fmtDuration(elapsedMs()), "Paused · tap play to resume");
    } else if (next === "finalizing") {
      setStatus("Finishing recording", "A moment.");
    } else if (next === "uploading") {
      setStatus("Uploading 0%", "Keep this screen open.");
    } else if (next === "transcribing") {
      setStatus("Transcribing", "0:00 elapsed");
    } else {
      idleStatus();
    }
    updateJumpLatest();
  }

  function elapsedMs() {
    if (!startedAt) return 0;
    const paused = pausedAt ? Date.now() - pausedAt : 0;
    return Math.max(0, Date.now() - startedAt - pausedTotal - paused);
  }

  function startTimer() {
    stopTimer();
    timerId = window.setInterval(() => {
      if (state === "recording" || state === "paused") {
        els.statusMain.textContent = fmtDuration(elapsedMs());
      }
    }, 500);
  }

  function stopTimer() {
    if (timerId) window.clearInterval(timerId);
    timerId = 0;
  }

  function setProgress(value, indeterminate) {
    els.progress.hidden = false;
    els.progress.classList.toggle("is-indeterminate", Boolean(indeterminate));
    els.progressFill.style.width = indeterminate ? "" : `${Math.max(0, Math.min(100, value))}%`;
  }

  function hideProgress() {
    els.progress.hidden = true;
    els.progress.classList.remove("is-indeterminate");
    els.progressFill.style.width = "0";
  }

  function showError(message, retryable, title = "Couldn’t transcribe") {
    els.error.hidden = false;
    els.errorText.textContent = message;
    els.errorAction.hidden = false;
    els.errorAction.textContent = retryable ? "Retry" : "Dismiss";
    if (!retryable) lastAttempt = null;
    setStatus(title);
  }

  function hideError() {
    els.error.hidden = true;
    els.errorText.textContent = "";
    els.errorAction.hidden = true;
  }

  function setOnline(online) {
    serviceOnline = online;
    if (state === "idle" && els.error.hidden) idleStatus();
  }

  async function checkHealth() {
    try {
      const response = await fetch("/api/health", { cache: "no-store" });
      setOnline(response.ok);
    } catch (error) {
      setOnline(false);
    }
  }

  function openDb() {
    if (!("indexedDB" in window)) return Promise.reject(new Error("no indexeddb"));
    return new Promise((resolve, reject) => {
      const request = indexedDB.open(DB_NAME, DB_VERSION);
      request.onupgradeneeded = () => {
        const database = request.result;
        if (!database.objectStoreNames.contains(STORE)) {
          const store = database.createObjectStore(STORE, { keyPath: "id" });
          store.createIndex("createdAt", "createdAt");
        }
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
  }

  function requestResult(request) {
    return new Promise((resolve, reject) => {
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
  }

  async function readEntries() {
    if (!db) return [];
    const all = await requestResult(db.transaction(STORE, "readonly").objectStore(STORE).getAll());
    return all.sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)));
  }

  async function putEntry(entry) {
    if (!db) return;
    await new Promise((resolve, reject) => {
      const tx = db.transaction(STORE, "readwrite");
      tx.objectStore(STORE).put(entry);
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    });
  }

  async function removeEntryFromDb(id) {
    if (!db) return;
    await new Promise((resolve, reject) => {
      const tx = db.transaction(STORE, "readwrite");
      tx.objectStore(STORE).delete(id);
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    });
  }

  async function clearDb() {
    if (!db) return;
    await new Promise((resolve, reject) => {
      const tx = db.transaction(STORE, "readwrite");
      tx.objectStore(STORE).clear();
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    });
  }

  function showBanner(text) {
    els.banner.hidden = false;
    els.bannerText.textContent = text;
  }

  function hideBanner() {
    els.banner.hidden = true;
    els.bannerText.textContent = "";
  }

  function visibleEntries() {
    if (!query) return entries;
    return entries.filter((entry) => {
      const haystack = `${entry.text} ${entry.source || ""}`.toLowerCase();
      return haystack.includes(query);
    });
  }

  function entryAction(label, iconName, onClick) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "entry-action";
    button.setAttribute("aria-label", label);
    button.title = label;
    icon(button, iconName);
    button.addEventListener("click", (event) => {
      event.stopPropagation();
      onClick(button);
    });
    return button;
  }

  function entryFilename(entry) {
    const date = new Date(entry.createdAt);
    const stamp = Number.isNaN(date.getTime()) ? new Date().toISOString() : date.toISOString();
    return `voice-note-${stamp.slice(0, 16).replace(/[:T]/g, "-")}.txt`;
  }

  function makeEntry(entry, animate) {
    const article = document.createElement("article");
    article.className = "entry" + (animate ? " is-new" : "");
    article.dataset.id = entry.id;

    const head = document.createElement("div");
    head.className = "entry-head";

    const time = document.createElement("time");
    time.dateTime = entry.createdAt;
    time.textContent = fmtTime(entry.createdAt);
    time.className = "entry-time";

    const duration = document.createElement("span");
    duration.className = "entry-duration";
    duration.textContent = fmtDuration(entry.durationMs || 0);

    head.append(time, duration);
    if (entry.source === "upload") {
      const source = document.createElement("span");
      source.className = "entry-source";
      source.textContent = "Uploaded";
      head.appendChild(source);
    }

    const when = fmtTime(entry.createdAt);
    const suffix = when ? ` from ${when}` : "";
    const actions = document.createElement("div");
    actions.className = "entry-actions";
    actions.append(
      entryAction(`Delete transcript${suffix}`, "#i-trash", () => deleteEntry(entry)),
      entryAction(`Download transcript${suffix}`, "#i-download", () =>
        downloadText(entryFilename(entry), `${entry.text}\n`)
      ),
      entryAction(`Copy transcript${suffix}`, "#i-copy", (button) => copyText(entry.text, button))
    );
    head.appendChild(actions);

    const text = document.createElement("p");
    text.className = "entry-text";
    text.textContent = entry.text;

    article.append(head, text);
    return article;
  }

  function render(animateId) {
    const visible = visibleEntries();
    els.entries.replaceChildren();
    const groups = new Map();
    for (const entry of visible) {
      const date = new Date(entry.createdAt);
      const key = Number.isNaN(date.getTime()) ? "unknown" : dateKey(date);
      if (!groups.has(key)) groups.set(key, { date, entries: [] });
      groups.get(key).entries.push(entry);
    }

    for (const group of groups.values()) {
      const section = document.createElement("section");
      section.className = "group";
      const title = document.createElement("h2");
      title.className = "group-title";
      title.textContent = group.date && !Number.isNaN(group.date.getTime()) ? groupLabel(group.date) : "Earlier";
      section.appendChild(title);
      for (const entry of group.entries) {
        section.appendChild(makeEntry(entry, entry.id === animateId));
      }
      els.entries.appendChild(section);
    }

    const hasEntries = entries.length > 0;
    const hasVisible = visible.length > 0;
    els.empty.hidden = hasEntries || searching;
    els.history.hidden = !hasEntries && !searching;
    els.searchbar.hidden = !searching;
    els.noResults.hidden = !(searching && !hasVisible);
    els.searchCount.textContent = searching ? `${visible.length} of ${entries.length}` : "";
    if (searching && !hasVisible) {
      els.noResults.textContent = query ? `No notes match “${els.searchInput.value.trim()}”.` : "Start typing to search.";
    }
    els.searchOpen.disabled = !hasEntries;
    els.searchQuick.hidden = !hasEntries;
    els.exportJson.disabled = !hasEntries;
    els.exportText.disabled = !hasEntries;
    els.clearOpen.disabled = !hasEntries;
    updateStorageNote();
    if (state === "idle") idleStatus();
    updateJumpLatest();
  }

  function updateStorageNote() {
    if (!els.storageNote) return;
    const count = entries.length;
    const bytes = entries.reduce((sum, entry) => sum + (entry.text ? entry.text.length : 0), 0);
    const size = bytes > 1024 ? `${Math.round(bytes / 1024)} KB` : `${bytes} B`;
    els.storageNote.textContent = count
      ? `${count} ${count === 1 ? "note" : "notes"} · about ${size} of text, stored in this browser.`
      : "Notes are stored in this browser only.";
  }

  async function saveEntry(entry) {
    entries.push(entry);
    entries.sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)));
    render(entry.id);
    scrollToLatest("smooth");
    if (!db) return;
    try {
      await putEntry(entry);
    } catch (error) {
      dbFailed = true;
      showBanner("This browser can’t save history. Notes will disappear when you close this tab.");
    }
  }

  function copyText(text, button) {
    const done = () => {
      showToast("Copied to clipboard.");
      if (button) {
        const use = button.querySelector("use");
        if (use) use.setAttribute("href", "#i-check");
        button.classList.add("is-copied");
        window.setTimeout(() => {
          if (use) use.setAttribute("href", "#i-copy");
          button.classList.remove("is-copied");
        }, 1400);
      }
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(done).catch(() => fallbackCopy(text, done));
    } else {
      fallbackCopy(text, done);
    }
  }

  function fallbackCopy(text, done) {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    try {
      document.execCommand("copy");
      done();
    } catch (error) {
      showToast("Couldn’t copy. Select the text and copy manually.");
    } finally {
      area.remove();
    }
  }

  function downloadText(filename, text, type = "text/plain") {
    const blob = new Blob([text], { type: `${type};charset=utf-8` });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 2000);
  }

  function showToast(text, actionLabel, action, duration = 3000) {
    window.clearTimeout(toastTimer);
    toastAction = action || null;
    els.toastText.textContent = text;
    els.toast.hidden = false;
    els.toastAction.hidden = !actionLabel;
    els.toastAction.textContent = actionLabel || "";
    if (actionLabel) els.toastAction.focus({ preventScroll: true });
    updateJumpLatest();
    toastTimer = window.setTimeout(hideToast, duration);
  }

  function hideToast() {
    window.clearTimeout(toastTimer);
    toastTimer = 0;
    toastAction = null;
    els.toast.hidden = true;
    els.toastAction.hidden = true;
    updateJumpLatest();
  }

  function deleteEntry(entry) {
    if (pendingDelete) finalizePendingDelete();
    entries = entries.filter((item) => item.id !== entry.id);
    render();
    removeEntryFromDb(entry.id).catch(() => {
      showBanner("This browser couldn’t update history.");
    });
    pendingDelete = entry;
    showToast("Note deleted.", "Undo", () => {
      if (!pendingDelete) return;
      const restored = pendingDelete;
      pendingDelete = null;
      window.clearTimeout(deleteTimer);
      entries.push(restored);
      entries.sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)));
      render(restored.id);
      putEntry(restored).catch(() => showBanner("This browser couldn’t restore the note."));
      hideToast();
    }, 8000);
    window.clearTimeout(deleteTimer);
    deleteTimer = window.setTimeout(finalizePendingDelete, 8000);
  }

  function finalizePendingDelete() {
    pendingDelete = null;
    window.clearTimeout(deleteTimer);
  }

  function exportJson() {
    if (!entries.length) return;
    downloadText(
      `voice-notes-${new Date().toISOString().slice(0, 10)}.json`,
      JSON.stringify({ app: "voice-notes", version: 1, exportedAt: new Date().toISOString(), entries }, null, 2),
      "application/json"
    );
    showToast("Export created in this browser.");
  }

  function exportText() {
    if (!entries.length) return;
    const body = entries
      .map((entry) => {
        const date = new Date(entry.createdAt);
        const when = Number.isNaN(date.getTime()) ? "" : date.toLocaleString();
        return `${when} · ${fmtDuration(entry.durationMs || 0)}\n${entry.text}`;
      })
      .join("\n\n---\n\n");
    downloadText(`voice-notes-${new Date().toISOString().slice(0, 10)}.txt`, `${body}\n`);
    showToast("Export created in this browser.");
  }

  async function importJson(file) {
    if (!file) return;
    if (file.size > 5 * 1024 * 1024) {
      showToast("That import file is too large.");
      return;
    }
    try {
      const data = JSON.parse(await file.text());
      if (!data || !Array.isArray(data.entries)) throw new Error("bad shape");
      let added = 0;
      let skipped = 0;
      const existing = new Set(entries.map((entry) => entry.id));
      for (const item of data.entries) {
        if (!item || typeof item.text !== "string" || !item.text.trim()) {
          skipped += 1;
          continue;
        }
        const id = typeof item.id === "string" && item.id ? item.id : newId();
        if (existing.has(id)) {
          skipped += 1;
          continue;
        }
        const createdAt = Number.isNaN(new Date(item.createdAt).getTime())
          ? new Date().toISOString()
          : new Date(item.createdAt).toISOString();
        const next = {
          id,
          text: item.text,
          createdAt,
          durationMs: Number.isFinite(item.durationMs) ? Math.max(0, item.durationMs) : 0,
          source: item.source === "upload" ? "upload" : "microphone",
        };
        existing.add(id);
        entries.push(next);
        if (db) await putEntry(next);
        added += 1;
      }
      entries.sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)));
      render();
      scrollToLatest("auto");
      showToast(`${added} imported${skipped ? `, ${skipped} skipped` : ""}.`);
    } catch (error) {
      showToast("That file isn’t a valid voice-notes export.");
    }
  }

  function openSearch() {
    if (!entries.length) return;
    closeSheet();
    searching = true;
    query = "";
    els.searchInput.value = "";
    els.searchbar.hidden = false;
    render();
    els.searchInput.focus();
    els.feed.scrollTop = 0;
  }

  function closeSearch() {
    searching = false;
    query = "";
    els.searchInput.value = "";
    els.searchbar.hidden = true;
    render();
    scrollToLatest("auto");
  }

  function openSheet() {
    els.sheet.showModal();
    els.sheet.focus({ preventScroll: true });
    updateStorageNote();
    checkHealth();
    updateJumpLatest();
  }

  function closeSheet() {
    if (els.sheet.open) els.sheet.close();
    updateJumpLatest();
  }

  function rotateEmpty() {
    let last = -1;
    let seen = false;
    try {
      seen = localStorage.getItem("asr-empty-seen") === "1";
      const stored = Number(localStorage.getItem("asr-empty-variant"));
      if (Number.isInteger(stored)) last = stored;
    } catch (error) {
      /* Random is fine. */
    }
    let index = 0;
    if (seen) {
      index = Math.floor(Math.random() * EMPTY_VARIANTS.length);
      if (EMPTY_VARIANTS.length > 1 && index === last) {
        index = (index + 1) % EMPTY_VARIANTS.length;
      }
    }
    try {
      localStorage.setItem("asr-empty-seen", "1");
      localStorage.setItem("asr-empty-variant", String(index));
    } catch (error) {
      /* Optional. */
    }
    const [lead, follow] = EMPTY_VARIANTS[index];
    els.emptyLead.textContent = lead;
    els.emptyFollow.textContent = follow;
  }

  function selectTab(tabId) {
    for (const tab of els.sheetTabs) {
      const selected = tab.id === tabId;
      tab.setAttribute("aria-selected", String(selected));
      tab.tabIndex = selected ? 0 : -1;
      const panel = document.getElementById(tab.getAttribute("aria-controls"));
      if (panel) panel.hidden = !selected;
    }
    if (els.sheetBody) els.sheetBody.scrollTop = 0;
  }

  function applyTheme(pref) {
    settings.theme = pref;
    try {
      localStorage.setItem("asr-theme", pref);
    } catch (error) {
      /* Preferences are optional. */
    }
    const dark = pref === "dark" || (pref === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    document.documentElement.dataset.themePref = pref;
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute("content", dark ? "#0b0b0a" : "#f7f7f4");
    for (const chip of els.themeChips.querySelectorAll(".chip")) {
      chip.setAttribute("aria-pressed", String(chip.dataset.value === pref));
    }
  }

  function buildChips(container, options, current, onSelect) {
    container.replaceChildren(
      ...options.map(([value, label, description, disabled]) => {
        const chip = document.createElement("button");
        chip.type = "button";
        chip.className = "chip";
        chip.dataset.value = value;
        chip.textContent = label;
        chip.setAttribute("aria-pressed", String(value === current));
        if (description) chip.title = description;
        if (disabled) {
          chip.disabled = true;
          chip.setAttribute("aria-disabled", "true");
        } else {
          chip.addEventListener("click", () => onSelect(value));
        }
        return chip;
      })
    );
  }

  function languageOptions(model) {
    return LANGUAGE_OPTIONS_BY_MODEL[model] || COHERE_LANGUAGE_OPTIONS;
  }

  function defaultLanguage(model) {
    if (model === "tinyasr") return validLanguage(model, "en") ? "en" : (TINYASR_LANGUAGE_OPTIONS[0]?.[0] || "en");
    return model === "maya" ? "hi" : "auto";
  }

  function validLanguage(model, value) {
    return languageOptions(model).some(([option]) => option === value);
  }

  function languageNote(model, value) {
    const option = languageOptions(model).find(([optionValue]) => optionValue === value);
    if (option?.[2]) return option[2];
    if (model === "tinyasr") {
      return value === "hi"
        ? "Hindi text is in Devanagari. For Roman Hinglish, use Maya."
        : "Choose the spoken language and preferred script. TinyASR doesn’t detect the language automatically.";
    }
    if (value === "auto") return "Auto detects the spoken language. Cohere supports 14 languages; no Hindi.";
    return `${option ? option[1] : value} is sent as Cohere's language hint. Auto is the default.`;
  }

  function persistLanguage(model, value) {
    try {
      localStorage.setItem(`asr-language-${model}`, value);
    } catch (error) {
      /* Optional. */
    }
  }

  function renderLanguage() {
    const picker = $("language-picker");
    const usePicker = settings.model === "tinyasr";
    picker.hidden = !usePicker;
    els.langChips.hidden = usePicker;
    if (usePicker) {
      picker.replaceChildren(...languageOptions(settings.model).map(([value, name]) => new Option(name, value)));
      picker.value = settings.language;
    } else {
      buildChips(els.langChips, languageOptions(settings.model), settings.language, setLanguage);
    }
    if (els.languageNote) els.languageNote.textContent = languageNote(settings.model, settings.language);
  }

  function setModel(value) {
    if (settings.model === value || !MODEL_OPTIONS.some(([option]) => option === value)) return;
    settings.model = value;
    settings.language = validLanguage(value, languageByModel[value]) ? languageByModel[value] : defaultLanguage(value);
    languageByModel[value] = settings.language;
    persistLanguage(value, settings.language);
    try {
      localStorage.setItem("asr-model", value);
    } catch (error) {
      /* Optional. */
    }
    for (const chip of els.modelChips.querySelectorAll(".chip")) {
      chip.setAttribute("aria-pressed", String(chip.dataset.value === value));
    }
    renderModelNote();
    renderLanguage();
    renderVad();
  }
  function renderModelNote() {
    const description = MODEL_OPTIONS.find(([value]) => value === settings.model)[2];
    const timing = liveModels.has(settings.model) ? "Live preview while recording." : "Transcript after you stop.";
    $("model-note").textContent = `${description}. ${timing}`;
  }

  function setLanguage(value) {
    if (!validLanguage(settings.model, value)) return;
    settings.language = value;
    languageByModel[settings.model] = value;
    persistLanguage(settings.model, value);
    for (const chip of els.langChips.querySelectorAll(".chip")) {
      chip.setAttribute("aria-pressed", String(chip.dataset.value === value));
    }
    if (els.languageNote) els.languageNote.textContent = languageNote(settings.model, value);
  }

  function setVad(value) {
    settings.vad = Boolean(value);
    try {
      localStorage.setItem("asr-vad", settings.vad ? "1" : "0");
    } catch (error) {
      /* Optional. */
    }
    renderVad();
  }
  function renderVad() {
    const fixed = settings.model === "tinyasr";
    els.vad.disabled = fixed;
    els.vad.setAttribute("aria-checked", String(fixed || settings.vad));
    $("vad-note").textContent = fixed ? "Always on for TinyASR." : "Trims pauses before transcription.";
  }

  function loadSettings() {
    try {
      const theme = localStorage.getItem("asr-theme");
      if (theme === "light" || theme === "dark" || theme === "system") settings.theme = theme;
      const model = localStorage.getItem("asr-model");
      if (model && MODEL_OPTIONS.some(([value]) => value === model)) settings.model = model;
      const legacyLanguage = localStorage.getItem("asr-language");
      const storedCohere = localStorage.getItem("asr-language-cohere");
      const storedMaya = localStorage.getItem("asr-language-maya");
      const cohere = validLanguage("cohere", storedCohere)
        ? storedCohere
        : validLanguage("cohere", legacyLanguage)
          ? legacyLanguage
          : "auto";
      const maya = validLanguage("maya", storedMaya)
        ? storedMaya
        : validLanguage("maya", legacyLanguage)
          ? legacyLanguage
          : "hi";
      const storedTiny = localStorage.getItem("asr-language-tinyasr");
      const tinyasr = validLanguage("tinyasr", storedTiny) ? storedTiny : defaultLanguage("tinyasr");
      languageByModel = { cohere, maya, tinyasr };
      settings.language = languageByModel[settings.model];
      persistLanguage("cohere", cohere);
      persistLanguage("maya", maya);
      const vad = localStorage.getItem("asr-vad");
      if (vad === "0" || vad === "1") settings.vad = vad === "1";
    } catch (error) {
      /* Defaults. */
    }
    buildChips(els.modelChips, MODEL_OPTIONS, settings.model, setModel);
    renderModelNote();
    renderLanguage();
    buildChips(els.themeChips, THEME_OPTIONS, settings.theme, applyTheme);
    setVad(settings.vad);
    applyTheme(settings.theme);
  }

  function pickMime() {
    if (!window.MediaRecorder || !MediaRecorder.isTypeSupported) return "";
    const types = [
      "audio/webm;codecs=opus",
      "audio/mp4;codecs=mp4a.40.2",
      "audio/mp4",
      "audio/ogg;codecs=opus",
    ];
    return types.find((type) => MediaRecorder.isTypeSupported(type)) || "";
  }

  function startWave(input) {
    const bars = Array.from(els.wave.querySelectorAll("span"));
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      bars.forEach((bar, index) => {
        bar.style.transform = `scaleY(${(0.18 + 0.2 * Math.abs(Math.sin(index * 0.7))).toFixed(3)})`;
      });
      return;
    }
    try {
      if (!audioCtx) audioCtx = new (window.AudioContext || window.webkitAudioContext)();
      audioCtx.resume().catch(() => {});
      const source = audioCtx.createMediaStreamSource(input);
      analyser = audioCtx.createAnalyser();
      analyser.fftSize = 1024;
      analyser.smoothingTimeConstant = 0.75;
      source.connect(analyser);
      const data = new Uint8Array(analyser.fftSize);
      const bucket = Math.floor(data.length / bars.length);
      const levels = new Array(bars.length).fill(0);
      let last = 0;
      const draw = (now) => {
        if (!analyser) return;
        if (now - last > 110) {
          last = now;
          analyser.getByteTimeDomainData(data);
          const paused = state === "paused";
          for (let bar = 0; bar < bars.length; bar += 1) {
            let sum = 0;
            const start = bar * bucket;
            for (let index = start; index < start + bucket; index += 1) {
              const value = (data[index] - 128) / 128;
              sum += value * value;
            }
            const rms = Math.sqrt(sum / bucket);
            const target = paused || rms < 0.007 ? 0 : Math.min(1, Math.sqrt(rms) * 4.6);
            levels[bar] += (target - levels[bar]) * (target > levels[bar] ? 0.32 : 0.18);
            const height = 0.14 + levels[bar] * 0.8;
            bars[bar].style.transform = `scaleY(${height.toFixed(3)})`;
          }
        }
        waveRaf = window.requestAnimationFrame(draw);
      };
      draw(0);
    } catch (error) {
      analyser = null;
    }
  }

  function stopLivePreview(keepText = false) {
    if (livePreview) {
      const preview = livePreview;
      livePreview = null;
      window.clearTimeout(preview.timeout);
      window.clearInterval(preview.heartbeat);
      preview.source?.disconnect();
      preview.node?.disconnect();
      if (preview.node) preview.node.port.onmessage = null;
      preview.socket.close();
    }
    if (keepText) return;
    $("live-preview").hidden = true;
    $("live-preview-text").hidden = true;
    $("live-preview-text").textContent = "";
    $("live-preview-status").textContent = "";
  }
  function updateLivePause(paused) {
    if (!livePreview?.node || livePreview.socket.readyState !== WebSocket.OPEN) return;
    livePreview.node.port.postMessage(paused ? "paused" : "active");
    if (paused) livePreview.socket.send("paused");
    $("live-preview-status").textContent = paused ? "Live preview paused" : "Live preview · only the final transcript is saved";
  }
  async function startLivePreview(input, modelSettings, context) {
    if (!liveModels.has(modelSettings.model)) return;
    const panel = $("live-preview");
    const status = $("live-preview-status");
    const text = $("live-preview-text");
    panel.hidden = false;
    scrollToLatest("auto");
    const unavailable = () => {
      stopLivePreview(true);
      status.textContent = "Live preview is unavailable. Your recording continues.";
    };
    if (!context?.audioWorklet || context.sampleRate !== 16000 || !window.WebSocket) {
      unavailable();
      return;
    }
    status.textContent = "Connecting live preview…";
    const url = new URL("/api/live", location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    url.searchParams.set("model", modelSettings.model);
    url.searchParams.set("language", modelSettings.language);
    let socket;
    try {
      socket = new WebSocket(url);
    } catch (error) {
      unavailable();
      return;
    }
    const preview = { socket };
    livePreview = preview;
    preview.timeout = window.setTimeout(() => {
      if (livePreview === preview) unavailable();
    }, 5000);
    try {
      await Promise.all([
        context.audioWorklet.addModule("/api/live-audio.js"),
        new Promise((resolve, reject) => {
          socket.addEventListener("open", resolve, { once: true });
          socket.addEventListener("close", reject, { once: true });
        }),
      ]);
      if (livePreview !== preview) return;
      window.clearTimeout(preview.timeout);
      preview.source = context.createMediaStreamSource(input);
      preview.node = new AudioWorkletNode(context, "speak-live-audio", { channelCount: 1, channelCountMode: "explicit" });
      preview.source.connect(preview.node);
      preview.node.connect(context.destination);
      preview.node.port.onmessage = ({ data }) => {
        if (livePreview !== preview || state !== "recording" || socket.readyState !== WebSocket.OPEN) return;
        if (socket.bufferedAmount > 64000) {
          unavailable();
          return;
        }
        socket.send(data);
      };
      socket.addEventListener("close", () => {
        if (livePreview === preview) unavailable();
      });
      socket.addEventListener("message", ({ data }) => {
        if (livePreview !== preview) return;
        try {
          const update = JSON.parse(data);
          if (typeof update.text !== "string") return;
          if (text.textContent === update.text) return;
          text.textContent = update.text;
          text.hidden = !update.text;
          if (pinnedToLatest) scrollToLatest("auto");
        } catch (error) {
          unavailable();
        }
      });
      preview.heartbeat = window.setInterval(() => {
        if (state === "paused" && socket.readyState === WebSocket.OPEN) socket.send("paused");
      }, 8000);
      updateLivePause(state === "paused");
    } catch (error) {
      if (livePreview === preview) unavailable();
    }
  }
  function cleanupCapture() {
    stopLivePreview();
    stopTimer();
    if (maxTimer) window.clearTimeout(maxTimer);
    maxTimer = 0;
    if (waveRaf) window.cancelAnimationFrame(waveRaf);
    waveRaf = 0;
    analyser = null;
    if (audioCtx) {
      audioCtx.close().catch(() => {});
      audioCtx = null;
    }
    if (stream) {
      stream.getTracks().forEach((track) => {
        track.onended = null;
        track.stop();
      });
      stream = null;
    }
    if (wakeLock && wakeLock.release) {
      wakeLock.release().catch(() => {});
      wakeLock = null;
    }
    els.wave.querySelectorAll("span").forEach((bar) => {
      bar.style.transform = "scaleY(0.16)";
    });
  }

  async function requestWakeLock() {
    if (!("wakeLock" in navigator)) return;
    const capture = stream;
    try {
      const lock = await navigator.wakeLock.request("screen");
      if (stream === capture) wakeLock = lock;
      else await lock.release();
    } catch (error) {
      /* Recording works without a wake lock. */
    }
  }

  function admissionMessage(payload, retryHeader) {
    const seconds = Number(payload.retry_after_seconds || retryHeader);
    const unit = seconds < 60 ? "second" : "minute";
    const wait = seconds < 60 ? seconds : Math.ceil(seconds / 60);
    return Number.isFinite(seconds) && seconds > 0
      ? `${payload.error} Try again in about ${wait} ${unit}${wait === 1 ? "" : "s"}.`
      : payload.error;
  }
  async function recordingBlock() {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 5000);
    try {
      const response = await fetch("/api/transcribe/availability", { cache: "no-store", signal: controller.signal });
      if (response.status === 204) return "";
      const detail = await response.json();
      if (detail.code && typeof detail.error === "string") {
        return admissionMessage(detail, response.headers.get("Retry-After"));
      }
    } catch (error) {
      // A failed check must not start the microphone.
    } finally {
      window.clearTimeout(timeout);
    }
    return "Couldn’t check transcription availability. Check your connection and try again.";
  }
  async function startRecording() {
    if (state !== "idle") return;
    hideError();
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia || !window.MediaRecorder) {
      showError("This browser doesn’t support microphone recording.", false);
      return;
    }
    const selected = { ...settings };
    setState("checking");
    try {
      const Audio = window.AudioContext || window.webkitAudioContext;
      audioCtx = new Audio(liveModels.has(selected.model) ? { sampleRate: 16000 } : undefined);
      // Unlock audio from the tap, but wait for admission before requesting mic access.
      audioCtx.resume().catch(() => {});
    } catch (error) {
      audioCtx = null;
    }
    const block = await recordingBlock();
    if (block) {
      cleanupCapture();
      setState("idle");
      showError(block, Boolean(lastAttempt), "Recording unavailable");
      return;
    }
    if (searching) closeSearch();
    setState("permission");
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
      });
    } catch (error) {
      if (audioCtx) audioCtx.close().catch(() => {});
      audioCtx = null;
      setState("idle");
      const message = error?.name === "NotAllowedError"
        ? "Allow microphone access in your browser’s settings for this site, then try again."
        : error?.name === "NotFoundError"
          ? "No microphone was found. Connect one and try again."
          : "Couldn’t open the microphone. If another app is using it, close that app and try again.";
      showError(message, Boolean(lastAttempt), "Microphone unavailable");
      return;
    }

    const mime = pickMime();
    try {
      recorder = new MediaRecorder(stream, mime ? { mimeType: mime, audioBitsPerSecond: 64000 } : undefined);
    } catch (error) {
      cleanupCapture();
      setState("idle");
      showError("Recording couldn’t start in this browser.", false);
      return;
    }

    chunks = [];
    finalizing = false;
    interrupted = false;
    limitHit = false;
    recorder.ondataavailable = (event) => {
      if (event.data && event.data.size) chunks.push(event.data);
    };
    recorder.onstop = finishRecording;
    recorder.onerror = handleRecorderError;
    if (recorder.stream) {
      recorder.stream.getAudioTracks().forEach((track) => {
        track.onended = handleRecorderError;
      });
    }
    try {
      recorder.start(1000);
    } catch (error) {
      cleanupCapture();
      recorder = null;
      setState("idle");
      showError("Recording couldn’t start in this browser.", Boolean(lastAttempt), "Recording unavailable");
      return;
    }
    captureSettings = selected;
    startedAt = Date.now();
    pausedAt = 0;
    pausedTotal = 0;
    setState("recording");
    startTimer();
    startWave(stream);
    startLivePreview(stream, selected, audioCtx);
    requestWakeLock();
    maxTimer = window.setTimeout(stopAtLimit, MAX_RECORD_MS + 20);
  }

  function stopAtLimit() {
    if (state !== "recording" && state !== "paused") return;
    limitHit = true;
    stopRecording();
  }

  function stopRecording() {
    if (finalizing) return;
    if (!recorder || recorder.state === "inactive") {
      finishRecording();
      return;
    }
    finalizing = true;
    setState("finalizing");
    try {
      recorder.stop();
    } catch (error) {
      finishRecording();
    }
  }

  function handleRecorderError() {
    if (finalizing) return;
    if (chunks.length) {
      interrupted = true;
      finalizing = true;
      setState("finalizing");
      setStatus("Recording interrupted", "Kept what was captured.");
      try {
        if (recorder && recorder.state !== "inactive") recorder.stop();
        else finishRecording();
      } catch (error) {
        finishRecording();
      }
      return;
    }
    cleanupCapture();
    recorder = null;
    setState("idle");
    showError("Recording stopped unexpectedly. Try again.", false);
  }

  function finishRecording() {
    if (!startedAt && !chunks.length) return;
    const durationMs = elapsedMs();
    const type = (recorder && recorder.mimeType) || "audio/webm";
    const blob = new Blob(chunks, { type });
    const selected = captureSettings;
    captureSettings = null;
    chunks = [];
    cleanupCapture();
    recorder = null;
    startedAt = 0;
    pausedAt = 0;
    pausedTotal = 0;
    finalizing = false;

    if (blob.size < 900 || durationMs < 400) {
      setState("idle");
      showError("That recording was too short. Tap the mic and try again.", false);
      return;
    }
    const extension = type.includes("mp4") ? "m4a" : type.includes("ogg") ? "ogg" : "webm";
    const note = interrupted ? "Recording interrupted — transcribing what was captured." : null;
    transcribe(blob, durationMs, `recording.${extension}`, note, selected);
    interrupted = false;
    if (limitHit) {
      limitHit = false;
      showToast("Stopped at the 10-minute limit.");
    }
  }

  function pauseRecording() {
    if (state === "recording" && recorder && recorder.state === "recording") {
      recorder.pause();
      pausedAt = Date.now();
      setState("paused");
      updateLivePause(true);
      startTimer();
    } else if (state === "paused" && recorder && recorder.state === "paused") {
      recorder.resume();
      pausedTotal += Date.now() - pausedAt;
      pausedAt = 0;
      setState("recording");
      updateLivePause(false);
    }
  }

  function transcribe(blob, durationMs, name, note, recordedSettings) {
    hideError();
    const selected = recordedSettings || { ...settings };
    lastAttempt = { blob, durationMs, name, note, selected };
    const jobId = newId();
    const form = new FormData();
    form.append("file", blob, name);
    form.append("model", selected.model);
    form.append("vad", selected.model === "tinyasr" || selected.vad ? "true" : "false");
    if (selected.language !== "auto") form.append("language", selected.language);

    setState("uploading");
    startUploadProgress();
    transcribeStart = Date.now();
    const xhr = new XMLHttpRequest();
    transcribeXhr = xhr;
    xhr.open("POST", "/api/transcribe");
    xhr.setRequestHeader("X-Job-Id", jobId);
    xhr.responseType = "json";
    xhr.timeout = 15 * 60 * 1000;

    xhr.upload.onprogress = (event) => {
      if (!event.lengthComputable) return;
      const percent = Math.round((event.loaded / event.total) * 100);
      setProgress(percent, false);
      setStatus(`Uploading ${percent}%`, "Keep this screen open.");
    };
    xhr.upload.onload = () => {
      if (state !== "uploading") return;
      setState("transcribing");
      setProgress(0, true);
      startTranscribeTimer();
      startQueueWatch(jobId);
    };
    xhr.onload = () => {
      stopQueueWatch();
      const data = xhr.response && typeof xhr.response === "object" ? xhr.response : null;
      if (xhr.status < 200 || xhr.status >= 300) {
        const message = (xhr.status === 429 || xhr.status === 503) && data?.code && typeof data.error === "string"
          ? `${admissionMessage(data, xhr.getResponseHeader("Retry-After"))} Your audio is ready to retry.`
          : mapError(xhr.status, data);
        failTranscription(message);
        return;
      }
      const text = data && typeof data.text === "string" ? data.text.trim() : "";
      if (!text) {
        failTranscription("No speech was detected. Try again closer to the microphone.");
        return;
      }
      stopTranscribeTimer();
      hideProgress();
      const entry = {
        id: newId(),
        text,
        createdAt: new Date().toISOString(),
        durationMs: Math.max(0, Math.round(durationMs || 0)),
        source: name.startsWith("recording.") ? "microphone" : "upload",
      };
      saveEntry(entry).then(() => {
        lastAttempt = null;
        setState("idle");
        setOnline(true);
        hideError();
        if (note) showToast(note);
        els.live.textContent = "Transcript saved.";
      });
    };
    xhr.onerror = () => failTranscription("Connection lost. Your recording is still here — try again.");
    xhr.ontimeout = () => failTranscription("The transcription timed out. Try again.");
    xhr.onabort = () => {
      stopQueueWatch();
      stopTranscribeTimer();
      hideProgress();
      transcribeXhr = null;
      lastAttempt = null;
      setState("idle");
      hideError();
      showToast("Transcription cancelled.");
    };
    xhr.send(form);
  }

  function startUploadProgress() {
    setProgress(0, false);
  }

  function startTranscribeTimer() {
    stopTranscribeTimer();
    transcribeStart = Date.now();
    transcribeTimer = window.setInterval(() => {
      if (state !== "transcribing" || queueState === "queued") return;
      els.statusSub.textContent = `${fmtDuration(Date.now() - transcribeStart)} elapsed`;
    }, 500);
  }

  function startQueueWatch(jobId) {
    stopQueueWatch();
    queueJob = jobId;
    els.queueLive.textContent = "";
    const tick = async () => {
      if (queueJob !== jobId || state !== "transcribing") return;
      try {
        const response = await fetch(`/api/queue/${encodeURIComponent(jobId)}`, { cache: "no-store" });
        if (response.ok && queueJob === jobId && state === "transcribing") {
          const data = await response.json();
          if (data.state !== queueState) {
            queueState = data.state;
            if (data.state === "queued") els.queueLive.textContent = "Waiting in queue.";
            else if (data.state === "processing") els.queueLive.textContent = "Transcribing now.";
          }
          const elapsed = fmtDuration(Date.now() - transcribeStart);
          if (data.state === "queued") {
            const ahead = Number(data.position) || 0;
            setStatus("Waiting in queue", ahead > 0 ? `${ahead} ahead · ${elapsed}` : `Next up · ${elapsed}`);
          } else if (data.state === "processing") {
            setStatus("Transcribing", `${elapsed} elapsed`);
          }
        }
      } catch (error) {
        /* The upload may still be finishing; the next poll retries. */
      }
      if (queueJob === jobId) queueTimer = window.setTimeout(tick, 1200);
    };
    queueTimer = window.setTimeout(tick, 700);
  }

  function stopQueueWatch() {
    if (queueTimer) window.clearTimeout(queueTimer);
    queueTimer = 0;
    queueJob = "";
    queueState = "";
    els.queueLive.textContent = "";
  }

  function stopTranscribeTimer() {
    if (transcribeTimer) window.clearInterval(transcribeTimer);
    transcribeTimer = 0;
  }

  function reduceMotion() {
    return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  }

  function scrollToLatest(behavior = "auto") {
    const smooth = behavior === "smooth" && !reduceMotion();
    pinnedToLatest = true;
    if (smooth) latestScrollUntil = performance.now() + 900;
    updateJumpLatest();
    els.feed.scrollTo({
      top: els.feed.scrollHeight,
      behavior: smooth ? "smooth" : "auto",
    });
  }

  function updateJumpLatest() {
    const visible = entries.length > 0 && !searching && !pinnedToLatest &&
      state === "idle" && els.toast.hidden && !els.sheet.open;
    els.jumpLatest.hidden = !visible;
  }

  function mapError(status, data) {
    const detail = data && typeof data.error === "string"
      ? data.error
      : data && data.error && typeof data.error.message === "string"
        ? data.error.message
        : "";
    if (status === 413) return "That recording is over 64 MB. Try a shorter clip.";
    if (status === 415) return "That audio format isn’t supported.";
    if (status === 401 || status === 403) return "The transcription service rejected the request.";
    if (status === 400) return "That audio couldn’t be decoded. Try another file.";
    if (status === 422 && detail) return detail;
    if (status === 429 && detail) return detail;
    if (status === 502 || status === 503) return detail || "The service is busy. Try again in a moment.";
    if (status >= 500) {
      setOnline(false);
      return "The transcription engine is unavailable. Try again.";
    }
    return detail || "Transcription failed. Try again.";
  }

  function failTranscription(message) {
    stopQueueWatch();
    stopTranscribeTimer();
    hideProgress();
    transcribeXhr = null;
    setState("idle");
    showError(message, true);
    if (message.includes("unavailable") || message.includes("Connection")) setOnline(false);
  }

  function cancelTranscription() {
    if (transcribeXhr) transcribeXhr.abort();
  }

  function handleFile(file) {
    if (!file || state !== "idle") return;
    hideError();
    const lower = file.name.toLowerCase();
    if (!ALLOWED_EXTENSIONS.some((extension) => lower.endsWith(extension))) {
      showError("That file type isn’t supported. Try MP3, M4A, WAV, OGG, FLAC, or WebM.", false);
      return;
    }
    if (file.size > MAX_UPLOAD) {
      showError("That file is over 64 MB. Try a shorter clip.", false);
      return;
    }
    if (file.size < 100) {
      showError("That file is empty.", false);
      return;
    }
    const selected = { ...settings };
    setState("preparing");
    getAudioDuration(file).then((durationMs) => {
      if (durationMs > MAX_RECORD_MS) {
        setState("idle");
        showError("That file is longer than 10 minutes. Try a shorter clip.", false);
        return;
      }
      transcribe(file, durationMs, file.name, null, selected);
    });
  }

  function getAudioDuration(file) {
    return new Promise((resolve) => {
      const url = URL.createObjectURL(file);
      const audio = new Audio();
      let done = false;
      const finish = (value) => {
        if (done) return;
        done = true;
        URL.revokeObjectURL(url);
        resolve(value);
      };
      audio.preload = "metadata";
      audio.onloadedmetadata = () => finish(Number.isFinite(audio.duration) ? audio.duration * 1000 : 0);
      audio.onerror = () => finish(0);
      window.setTimeout(() => finish(0), 4000);
      audio.src = url;
    });
  }

  function clearAll() {
    if (!entries.length) return;
    els.confirmText.textContent = `This removes ${entries.length} ${entries.length === 1 ? "transcript" : "transcripts"} from this browser. It can’t be undone.`;
    els.confirmDelete.textContent = `Delete ${entries.length === 1 ? "note" : `${entries.length} notes`}`;
    els.confirm.showModal();
  }

  async function doClearAll() {
    els.confirm.close();
    entries = [];
    render();
    try {
      await clearDb();
      hideBanner();
    } catch (error) {
      showBanner("This browser couldn’t clear history.");
    }
    showToast("All notes deleted.");
  }

  async function loadHistory() {
    try {
      db = await openDb();
      entries = await readEntries();
    } catch (error) {
      dbFailed = true;
      entries = [];
      showBanner("This browser can’t save history. Notes will disappear when you close this tab.");
    }
    render();
    window.requestAnimationFrame(() => scrollToLatest("auto"));
  }

  function bind() {
    els.mic.addEventListener("click", () => {
      if (state === "recording" || state === "paused") stopRecording();
      else if (state === "idle") startRecording();
    });
    els.pause.addEventListener("click", pauseRecording);
    els.cancel.addEventListener("click", cancelTranscription);
    els.upload.addEventListener("click", () => els.file.click());
    els.settings.addEventListener("click", openSheet);
    els.sheetClose.addEventListener("click", closeSheet);
    for (const [index, tab] of els.sheetTabs.entries()) {
      tab.addEventListener("click", () => selectTab(tab.id));
      tab.addEventListener("keydown", (event) => {
        if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
        event.preventDefault();
        let next = index;
        if (event.key === "ArrowLeft") next = (index - 1 + els.sheetTabs.length) % els.sheetTabs.length;
        if (event.key === "ArrowRight") next = (index + 1) % els.sheetTabs.length;
        if (event.key === "Home") next = 0;
        if (event.key === "End") next = els.sheetTabs.length - 1;
        const target = els.sheetTabs[next];
        target.focus();
        selectTab(target.id);
      });
    }
    els.searchClose.addEventListener("click", closeSearch);
    els.searchQuick.addEventListener("click", openSearch);
    els.searchOpen.addEventListener("click", openSearch);
    els.exportJson.addEventListener("click", exportJson);
    els.exportText.addEventListener("click", exportText);
    els.importOpen.addEventListener("click", () => els.importFile.click());
    els.clearOpen.addEventListener("click", () => {
      closeSheet();
      clearAll();
    });
    els.confirmCancel.addEventListener("click", () => els.confirm.close());
    els.confirmDelete.addEventListener("click", doClearAll);
    els.errorAction.addEventListener("click", () => {
      if (state !== "idle") return;
      els.mic.focus({ preventScroll: true });
      if (els.errorAction.textContent === "Retry" && lastAttempt) {
        const attempt = lastAttempt;
        hideError();
        transcribe(attempt.blob, attempt.durationMs, attempt.name, attempt.note, attempt.selected);
      } else {
        hideError();
        setState("idle");
      }
    });
    els.toastAction.addEventListener("click", () => {
      if (toastAction) toastAction();
    });

    els.feed.addEventListener("scroll", () => {
      if (performance.now() < latestScrollUntil) {
        pinnedToLatest = true;
        updateJumpLatest();
        return;
      }
      pinnedToLatest = els.feed.scrollHeight - els.feed.clientHeight - els.feed.scrollTop < 32;
      updateJumpLatest();
    }, { passive: true });

    els.jumpLatest.addEventListener("click", () => {
      scrollToLatest("smooth");
    });

    window.addEventListener("resize", () => {
      if (pinnedToLatest && !searching) scrollToLatest("auto");
    });

    els.file.addEventListener("change", () => {
      const file = els.file.files && els.file.files[0];
      els.file.value = "";
      handleFile(file);
    });
    els.importFile.addEventListener("change", () => {
      const file = els.importFile.files && els.importFile.files[0];
      els.importFile.value = "";
      closeSheet();
      importJson(file);
    });

    els.searchInput.addEventListener("input", () => {
      query = els.searchInput.value.trim().toLowerCase();
      render();
    });

    els.vad.addEventListener("click", () => setVad(!settings.vad));
    $("language-picker").addEventListener("change", event => setLanguage(event.target.value));

    els.sheet.addEventListener("click", (event) => {
      if (event.target === els.sheet) closeSheet();
    });

    document.addEventListener("keydown", (event) => {
      if (event.key === "Escape") {
        if (els.confirm.open) {
          els.confirm.close();
          return;
        }
        if (els.sheet.open) {
          closeSheet();
          return;
        }
        if (searching) {
          closeSearch();
          return;
        }
        if (state === "recording" || state === "paused") {
          stopRecording();
          return;
        }
        if (state === "transcribing" || state === "uploading") {
          cancelTranscription();
        }
      }
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        openSearch();
      }
    });

    document.addEventListener("visibilitychange", () => {
      if (!document.hidden) {
        checkHealth();
        if ((state === "recording" || state === "paused") && recorder && recorder.state === "inactive" && chunks.length) {
          finishRecording();
        }
      }
    });

    window.addEventListener("beforeunload", (event) => {
      if (["recording", "paused", "finalizing", "preparing", "uploading", "transcribing"].includes(state) || lastAttempt) {
        event.preventDefault();
        event.returnValue = "";
      }
    });

    const media = window.matchMedia("(prefers-color-scheme: dark)");
    media.addEventListener?.("change", () => {
      if (settings.theme === "system") applyTheme("system");
    });

    window.setInterval(() => {
      if (!document.hidden) checkHealth();
    }, 30000);
  }

  function init() {
    bind();
    rotateEmpty();
    loadSettings();
    setState("idle");
    loadHistory();
    checkHealth();
  }

  init();
})();
