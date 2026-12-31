(() => {
  const $ = (id) => document.getElementById(id);
  let activeSerial = "";
  let activeIP = "";

  async function api(url, opts = {}) {
    const res = await fetch(url, opts);
    const text = await res.text();
    let data = text;
    try { data = JSON.parse(text); } catch (_) {}
    if (!res.ok) {
      throw new Error(typeof data === "object" && data.error ? data.error : text || `HTTP ${res.status}`);
    }
    return data;
  }

  function setStatus(id, msg, isErr = false) {
    const el = $(id);
    if (!el) return;
    el.textContent = msg;
    el.style.color = isErr ? "var(--danger)" : "var(--accent)";
  }

  function appendChat(role, text, metaHtml = "") {
    const log = $("chatLog");
    const empty = log.querySelector(".chat-empty");
    if (empty) empty.remove();
    const div = document.createElement("div");
    div.className = `msg ${role === "user" ? "msg-user" : "msg-bot"}`;
    div.innerHTML = `<div>${escapeHtml(text)}</div>${metaHtml ? `<div class="msg-meta">${metaHtml}</div>` : ""}`;
    log.appendChild(div);
    log.scrollTop = log.scrollHeight;
  }

  function escapeHtml(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function refreshVisionImage(mtime) {
    const img = $("visionImg");
    const ph = $("visionPlaceholder");
    img.src = `/api-sdk/last_vision_image?t=${Date.now()}`;
    img.onload = () => {
      img.style.display = "block";
      ph.style.display = "none";
    };
    if (mtime) {
      $("visionTime").textContent = new Date(mtime).toLocaleTimeString();
    }
  }

  async function loadOverview() {
    try {
      const d = await api("/api-sdk/mods_overview");
      activeSerial = d.serial || "";
      activeIP = d.ip || "";
      $("robotIdentity").textContent = `ESN ${activeSerial} · ${activeIP}`;
      if (activeIP) {
        $("linkWired").href = `http://${activeIP}:8080`;
        $("linkConsole").href = `http://${activeIP}:8888/consolevars`;
      }

      const dot = $("statusDot");
      dot.classList.toggle("online", !!d.online);
      $("tOnline").textContent = d.online ? "ONLINE" : "OFFLINE";
      $("tOnline").className = `pill-val ${d.online ? "ok" : "err"}`;

      $("tOS").textContent = d.os_version || "—";
      if (d.battery) {
        const chg = d.battery.is_charging ? " ⚡" : (d.battery.is_on_charger ? " 🔌" : "");
        $("tBattery").textContent = `${Number(d.battery.volts).toFixed(2)}V (${d.battery.status})${chg}`;
      }
      if (d.volume !== undefined) {
        const lvl = Number(d.volume.level);
        $("tVolume").textContent = `${d.volume.label} (${lvl}/5)`;
        $("tVolume").className = `pill-val ${lvl <= 1 ? "warn" : "ok"}`;
        $("volBadge").textContent = `${d.volume.label} (${lvl}/5)`;
        $("volumeButtons").querySelectorAll("[data-vol]").forEach((b) => {
          b.classList.toggle("active", Number(b.getAttribute("data-vol")) === lvl);
        });
      }
      if (d.active_llm && d.active_llm.model) {
        const hostTag = (d.active_llm.endpoint || "").includes("puppetmaster") ? "pm" : "ae";
        $("tModel").textContent = `${d.active_llm.model} (${hostTag})`;
        $("tModel").className = "pill-val ok";
      }
      $("tWhisper").textContent = d.whisper_online ? "ACTIVE :8178" : "OFFLINE";
      $("tWhisper").className = `pill-val ${d.whisper_online ? "ok" : "warn"}`;

      if (d.tts_config) {
        $("tVoice").textContent = d.tts_config.provider === "vector"
          ? "vector"
          : `${d.tts_config.provider}:${d.tts_config.voice || "default"}`;
        if (document.activeElement !== $("ttsProvider")) $("ttsProvider").value = d.tts_config.provider || "vector";
        if (document.activeElement !== $("ttsVoice")) $("ttsVoice").value = d.tts_config.voice || "";
        if (d.tts_config.volume && document.activeElement !== $("ttsVolume")) {
          $("ttsVolume").value = d.tts_config.volume;
          $("ttsVolumeVal").textContent = `${d.tts_config.volume}%`;
        }
      }

      $("tTriggers").textContent = d.has_custom_triggers ? "LOADED" : "NOT DEPLOYED";
      $("tTriggers").className = `pill-val ${d.has_custom_triggers ? "ok" : "warn"}`;
      if (d.home_assistant) {
        $("tHA").textContent = d.home_assistant.configured ? "CONNECTED" : "NEEDS TOKEN";
        $("tHA").className = `pill-val ${d.home_assistant.configured ? "ok" : "warn"}`;
        if (d.home_assistant.url && document.activeElement !== $("haURL")) {
          $("haURL").value = d.home_assistant.url;
          $("linkHA").href = d.home_assistant.url;
        }
      }
      $("tMemories").textContent = `${d.memory_count ?? 0} facts`;

      const cv = d.consolevars || {};
      if (cv.RainbowEyes_StepDelayMs !== undefined && document.activeElement !== $("rainbowSpeed")) {
        $("rainbowSpeed").value = cv.RainbowEyes_StepDelayMs;
        $("rainbowSpeedVal").textContent = `${cv.RainbowEyes_StepDelayMs} ms`;
      }
      if (cv.CustomTriggers_AutoFaceGreet !== undefined) {
        $("autoFaceGreet").checked = !!cv.CustomTriggers_AutoFaceGreet;
      }
      if (cv.CustomTriggers_FaceGreetCooldownSec !== undefined && document.activeElement !== $("faceCooldown")) {
        $("faceCooldown").value = cv.CustomTriggers_FaceGreetCooldownSec;
      }
      if (cv.VoicePitch !== undefined && document.activeElement !== $("voicePitch")) {
        $("voicePitch").value = cv.VoicePitch;
        $("voicePitchVal").textContent = String(cv.VoicePitch);
      }
      if (cv.Audio_SfxVolumePct !== undefined && document.activeElement !== $("sfxVolume")) {
        $("sfxVolume").value = cv.Audio_SfxVolumePct;
        $("sfxVolumeVal").textContent = `${cv.Audio_SfxVolumePct}%`;
      }
      if (cv.Audio_ProceduralVolumePct !== undefined && document.activeElement !== $("procVolume")) {
        $("procVolume").value = cv.Audio_ProceduralVolumePct;
        $("procVolumeVal").textContent = `${cv.Audio_ProceduralVolumePct}%`;
      }

      if (d.has_last_vision) {
        refreshVisionImage(d.last_vision_mtime);
      }

      renderProfiles(d.agent_config);
    } catch (err) {
      $("robotIdentity").textContent = `Overview error: ${err.message}`;
    }
  }

  let llmPollTimer = null;

  function populateEffortSelect(sel, efforts, currentVal) {
    if (!sel) return;
    const list = (efforts && efforts.length) ? efforts : ["server", "none", "low", "medium", "high", "xhigh", "max"];
    const norm = (!currentVal || currentVal === "default") ? "server" : currentVal;
    const opts = list.includes(norm) ? list : [...list, norm];
    sel.innerHTML = opts.map((e) => {
      const label = e === "server" ? "server (default)" : e;
      return `<option value="${escapeHtml(e)}">${escapeHtml(label)}</option>`;
    }).join("");
    sel.value = norm;
  }

  function renderProfiles(cfg, supportedEfforts) {
    if (!cfg || !cfg.profiles) return;
    if (cfg.profiles.fast && document.activeElement !== $("profFast")) {
      populateEffortSelect($("profFast"), supportedEfforts, cfg.profiles.fast.reasoning_effort);
    }
    if (cfg.profiles.deep && document.activeElement !== $("profDeep")) {
      populateEffortSelect($("profDeep"), supportedEfforts, cfg.profiles.deep.reasoning_effort);
    }
    if (cfg.profiles.vision && document.activeElement !== $("profVision")) {
      populateEffortSelect($("profVision"), supportedEfforts, cfg.profiles.vision.reasoning_effort);
    }
  }

  async function loadLLMModels() {
    try {
      const d = await api("/api-sdk/llm_models");
      const active = d.active || {};
      const hosts = d.hosts || [];
      const presets = d.presets || [];
      const sw = d.switch_status || {};

      if (active.endpoint && document.activeElement !== $("customLLMEndpoint")) {
        $("customLLMEndpoint").value = active.endpoint;
      }
      if (active.model && document.activeElement !== $("customLLMModel")) {
        $("customLLMModel").value = active.model;
      }
      if (active.model) {
        const hostTag = (active.endpoint || "").includes("puppetmaster") ? "pm" : "ae";
        $("tModel").textContent = `${active.model} (${hostTag})`;
        $("tModel").className = sw.switching ? "pill-val warn" : "pill-val ok";
      }

      const loadedByHost = {};
      $("llmHosts").innerHTML = hosts.map((h) => {
        if (h.online && h.loaded_model) loadedByHost[h.host] = h.loaded_model;
        return `<div class="host-chip">
          <span class="dot-sm ${h.online ? "up" : "down"}"></span>
          <strong>${escapeHtml(h.host)}</strong>
          <span class="muted">${h.online ? escapeHtml(h.loaded_model || "ready") : "offline"}</span>
        </div>`;
      }).join("");

      $("llmPresets").innerHTML = presets.map((p) => {
        const isActive = active.preset === p.id;
        const isLoaded = loadedByHost[p.host] && loadedByHost[p.host].toLowerCase() === p.model.toLowerCase();
        return `<button class="model-btn ${isActive ? "active" : ""}" data-preset="${escapeHtml(p.id)}" ${sw.switching ? "disabled" : ""}>
          <div class="model-btn-head">
            <span>${escapeHtml(p.label)}</span>
            ${isLoaded ? `<span class="loaded-tag">LOADED</span>` : ""}
          </div>
          <div class="model-btn-sub">${escapeHtml(p.description)}</div>
        </button>`;
      }).join("");

      $("llmPresets").querySelectorAll("[data-preset]").forEach((btn) => {
        btn.addEventListener("click", async () => {
          const preset = btn.getAttribute("data-preset");
          setStatus("llmStatus", `Switching AI model to ${preset}…`);
          try {
            const res = await api("/api-sdk/llm_switch", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ preset, switch_host: true }),
            });
            setStatus("llmStatus", res.message || `Switched to ${res.model}`);
            loadLLMModels();
            loadOverview();
          } catch (err) {
            setStatus("llmStatus", `Switch error: ${err.message}`, true);
          }
        });
      });

      if (sw.switching) {
        setStatus("llmStatus", `${sw.message || "Loading model on ae.local…"} (${sw.elapsed_s || 0}s)`);
        if (!llmPollTimer) {
          llmPollTimer = setInterval(loadLLMModels, 2500);
        }
      } else {
        if (llmPollTimer) {
          clearInterval(llmPollTimer);
          llmPollTimer = null;
        }
        if (sw.error) {
          setStatus("llmStatus", sw.error, true);
        } else if (sw.message) {
          setStatus("llmStatus", sw.message);
        }
      }
      const activePresetObj = presets.find((p) => p.id === active.preset);
      const supportedEfforts = activePresetObj ? activePresetObj.supported_efforts : null;
      if ($("llmSamplingNote")) {
        $("llmSamplingNote").textContent = activePresetObj && activePresetObj.server_sampling
          ? `· Server defaults: ${activePresetObj.server_sampling}`
          : "";
      }
      renderProfiles(d.router, supportedEfforts);
    } catch (err) {
      setStatus("llmStatus", `LLM probe error: ${err.message}`, true);
    }
  }

  async function loadMemories() {
    try {
      const d = await api(`/api-sdk/agent_memory?serial=${encodeURIComponent(activeSerial)}`);
      const list = d.memories || [];
      $("memCountLabel").textContent = `${list.length} facts`;
      $("tMemories").textContent = `${list.length} facts`;
      if (list.length === 0) {
        $("memList").innerHTML = `<div class="muted">No saved facts yet. Teach Vector via chat or add one below!</div>`;
        return;
      }
      $("memList").innerHTML = list.map((f) => `
        <div class="mem-item">
          <div>
            <div class="mem-key">${escapeHtml(f.key)}</div>
            <div class="mem-val">${escapeHtml(f.value)}</div>
          </div>
          <button class="btn btn-sm btn-danger" data-del-key="${escapeHtml(f.key)}"><i class="fa-solid fa-trash"></i></button>
        </div>
      `).join("");
      $("memList").querySelectorAll("[data-del-key]").forEach((btn) => {
        btn.addEventListener("click", async () => {
          const key = btn.getAttribute("data-del-key");
          await api(`/api-sdk/agent_memory?serial=${encodeURIComponent(activeSerial)}&key=${encodeURIComponent(key)}`, { method: "DELETE" });
          loadMemories();
        });
      });
    } catch (err) {
      $("memList").innerHTML = `<div class="muted err">${escapeHtml(err.message)}</div>`;
    }
  }

  async function sendChatPrompt(prompt, profileOverride = null) {
    const speak = $("chatSpeak").checked;
    const profile = profileOverride !== null ? profileOverride : $("chatProfile").value;
    appendChat("user", prompt);
    $("btnChatSend").disabled = true;
    try {
      const res = await api("/api-sdk/agent_prompt", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, prompt, profile, speak }),
      });
      const tools = (res.tool_calls || []).map((t) => `<span class="tool-tag">${escapeHtml(t.name)}</span>`).join("");
      const meta = `${tools} <span>profile:${escapeHtml(res.profile || "fast")}</span> <span>${res.latency_ms || 0} ms</span>`;
      appendChat("bot", res.reply || "(no text reply)", meta);
      if ((res.tool_calls || []).some((t) => t.name === "look_and_see")) {
        refreshVisionImage(new Date().toISOString());
        $("visionCaption").textContent = res.reply || "";
      }
      if ((res.tool_calls || []).some((t) => t.name.includes("memor") || t.name === "remember_fact" || t.name === "forget_fact")) {
        loadMemories();
      }
      return res;
    } catch (err) {
      appendChat("bot", `Error: ${err.message}`);
    } finally {
      $("btnChatSend").disabled = false;
    }
  }

  // Event wiring
  $("btnRefresh").addEventListener("click", () => { loadOverview(); loadMemories(); });

  $("chatForm").addEventListener("submit", (e) => {
    e.preventDefault();
    const val = $("chatInput").value.trim();
    if (!val) return;
    $("chatInput").value = "";
    sendChatPrompt(val);
  });

  document.querySelectorAll("[data-look]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const dir = btn.getAttribute("data-look");
      btn.disabled = true;
      $("visionCaption").textContent = `Looking ${dir} and analyzing…`;
      try {
        const res = await sendChatPrompt(`Use look_and_see with look_direction "${dir}" and briefly describe what you see.`, "vision");
        if (res && res.reply) $("visionCaption").textContent = res.reply;
      } finally {
        btn.disabled = false;
      }
    });
  });

  async function fireTrigger(payload) {
    setStatus("triggerStatus", `Sending ${payload.action}…`);
    try {
      const res = await api("/api-sdk/mods_trigger", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, ...payload }),
      });
      setStatus("triggerStatus", `OK: ${res.robot_response || res.func}`);
    } catch (err) {
      setStatus("triggerStatus", `Error: ${err.message}`, true);
    }
  }

  $("btnTriggerAlert").addEventListener("click", () => fireTrigger({
    action: "alert",
    level: Number($("alertLevel").value),
    message: $("triggerMessage").value,
  }));
  $("btnTriggerCheckIn").addEventListener("click", () => fireTrigger({
    action: "desk_checkin",
    message: $("triggerMessage").value,
  }));
  $("btnTriggerParty").addEventListener("click", () => fireTrigger({
    action: "party",
    duration_sec: Number($("partyDuration").value) || 8,
    message: "Party time!",
  }));
  $("btnTriggerStop").addEventListener("click", () => fireTrigger({ action: "stop" }));

  $("btnSaveAutoGreet").addEventListener("click", async () => {
    setStatus("triggerStatus", "Updating autonomous face-greet settings…");
    try {
      await api("/api-sdk/mods_consolevar", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, key: "CustomTriggers_AutoFaceGreet", value: $("autoFaceGreet").checked ? "1" : "0" }),
      });
      await api("/api-sdk/mods_consolevar", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, key: "CustomTriggers_FaceGreetCooldownSec", value: String($("faceCooldown").value || 300) }),
      });
      setStatus("triggerStatus", `Auto face-greet ${$("autoFaceGreet").checked ? "ON" : "OFF"} (cooldown ${$("faceCooldown").value}s)`);
    } catch (err) {
      setStatus("triggerStatus", `Error: ${err.message}`, true);
    }
  });

  $("eyeSwatches").querySelectorAll("[data-color]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const color = btn.getAttribute("data-color");
      setStatus("eyeStatus", `Setting eye color ${btn.textContent}…`);
      try {
        await api(`/api-sdk/eye_color?serial=${encodeURIComponent(activeSerial)}&color=${encodeURIComponent(color)}`);
        setStatus("eyeStatus", `Eyes set to ${btn.textContent}`);
      } catch (err) {
        setStatus("eyeStatus", `Error: ${err.message}`, true);
      }
    });
  });

  $("rainbowSpeed").addEventListener("input", () => {
    $("rainbowSpeedVal").textContent = `${$("rainbowSpeed").value} ms`;
  });
  $("rainbowSpeed").addEventListener("change", async () => {
    const val = $("rainbowSpeed").value;
    setStatus("eyeStatus", `Setting RainbowEyes_StepDelayMs = ${val} ms…`);
    try {
      await api("/api-sdk/mods_consolevar", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, key: "RainbowEyes_StepDelayMs", value: String(val) }),
      });
      setStatus("eyeStatus", `Rainbow speed updated to ${val} ms/step`);
    } catch (err) {
      setStatus("eyeStatus", `Error: ${err.message}`, true);
    }
  });

  $("overlayButtons").querySelectorAll("[data-overlay]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const ov = btn.getAttribute("data-overlay");
      setStatus("eyeStatus", `Applying face overlay: ${ov}…`);
      try {
        await api("/api-sdk/mods_consolevar", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ serial: activeSerial, face_overlay: ov }),
        });
        setStatus("eyeStatus", `Face overlay set to ${ov}`);
      } catch (err) {
        setStatus("eyeStatus", `Error: ${err.message}`, true);
      }
    });
  });

  $("memForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const key = $("memKey").value.trim();
    const value = $("memVal").value.trim();
    if (!key || !value) return;
    await api("/api-sdk/agent_memory", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ serial: activeSerial, key, value, category: "general" }),
    });
    $("memKey").value = "";
    $("memVal").value = "";
    loadMemories();
  });

  $("volumeButtons").querySelectorAll("[data-vol]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const vol = btn.getAttribute("data-vol");
      const label = btn.textContent;
      setStatus("ttsStatus", `Setting master volume to ${label} (${vol}/5)…`);
      try {
        await api(`/api-sdk/volume?serial=${encodeURIComponent(activeSerial)}&volume=${encodeURIComponent(vol)}`);
        $("volumeButtons").querySelectorAll("[data-vol]").forEach((b) => b.classList.toggle("active", b === btn));
        $("tVolume").textContent = `${label} (${vol}/5)`;
        $("tVolume").className = `pill-val ${Number(vol) <= 1 ? "warn" : "ok"}`;
        $("volBadge").textContent = `${label} (${vol}/5)`;
        setStatus("ttsStatus", `Master speaker volume set to ${label} (${vol}/5)`);
      } catch (err) {
        setStatus("ttsStatus", `Volume error: ${err.message}`, true);
      }
    });
  });

  $("sfxVolume").addEventListener("input", () => {
    $("sfxVolumeVal").textContent = `${$("sfxVolume").value}%`;
  });
  $("sfxVolume").addEventListener("change", async () => {
    const val = $("sfxVolume").value;
    setStatus("ttsStatus", `Setting SFX / Chirps volume = ${val}%…`);
    try {
      await api("/api-sdk/mods_consolevar", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, key: "Audio_SfxVolumePct", value: String(val) }),
      });
      setStatus("ttsStatus", `Sound Effects / Chirps set to ${val}% (saved on Vector)`);
    } catch (err) {
      setStatus("ttsStatus", `SFX volume error: ${err.message}`, true);
    }
  });

  $("procVolume").addEventListener("input", () => {
    $("procVolumeVal").textContent = `${$("procVolume").value}%`;
  });
  $("procVolume").addEventListener("change", async () => {
    const val = $("procVolume").value;
    setStatus("ttsStatus", `Setting Motor / Procedural SFX = ${val}%…`);
    try {
      await api("/api-sdk/mods_consolevar", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, key: "Audio_ProceduralVolumePct", value: String(val) }),
      });
      setStatus("ttsStatus", `Motor / Procedural SFX set to ${val}% (saved on Vector)`);
    } catch (err) {
      setStatus("ttsStatus", `Procedural volume error: ${err.message}`, true);
    }
  });

  $("voicePitch").addEventListener("input", () => {
    $("voicePitchVal").textContent = $("voicePitch").value;
  });
  $("voicePitch").addEventListener("change", async () => {
    const val = $("voicePitch").value;
    setStatus("ttsStatus", `Setting VoicePitch = ${val}…`);
    try {
      await api("/api-sdk/mods_consolevar", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, key: "VoicePitch", value: String(val) }),
      });
      setStatus("ttsStatus", `Voice pitch set to ${val}`);
    } catch (err) {
      setStatus("ttsStatus", `Pitch error: ${err.message}`, true);
    }
  });

  $("ttsVolume").addEventListener("input", () => {
    $("ttsVolumeVal").textContent = `${$("ttsVolume").value}%`;
  });

  $("btnSaveTTS").addEventListener("click", async () => {
    setStatus("ttsStatus", "Saving TTS voice…");
    try {
      const res = await api("/api-sdk/tts_config", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          provider: $("ttsProvider").value,
          voice: $("ttsVoice").value.trim(),
          volume: Number($("ttsVolume").value) || 85,
        }),
      });
      setStatus("ttsStatus", `Saved TTS: ${res.provider} (${res.voice || "default"}, gain ${res.volume}%)`);
      loadOverview();
    } catch (err) {
      setStatus("ttsStatus", `Error: ${err.message}`, true);
    }
  });

  $("btnTestSpeak").addEventListener("click", async () => {
    setStatus("ttsStatus", "Speaking test phrase…");
    try {
      const res = await api("/api-sdk/speak_test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, text: "Vector Mods dashboard audio check complete." }),
      });
      setStatus("ttsStatus", `Spoke via ${res.provider} (${res.latency_ms} ms)`);
    } catch (err) {
      setStatus("ttsStatus", `Error: ${err.message}`, true);
    }
  });

  async function loadHAEntities() {
    try {
      const cfg = await api("/api-sdk/ha_config");
      if (cfg.url && document.activeElement !== $("haURL")) {
        $("haURL").value = cfg.url;
        $("linkHA").href = cfg.url;
      }
      if (!cfg.configured) {
        $("tHA").textContent = "NEEDS TOKEN";
        $("tHA").className = "pill-val warn";
        $("haEntities").innerHTML = `<div class="muted">Paste a Home Assistant Long-Lived Access Token above (Profile → Security → Long-Lived Access Tokens in HA) and click Save &amp; Test.</div>`;
        return;
      }
      const d = await api("/api-sdk/ha_entities");
      const list = d.entities || [];
      $("tHA").textContent = `${list.length} devices`;
      $("tHA").className = "pill-val ok";
      if (list.length === 0) {
        $("haEntities").innerHTML = `<div class="muted">Connected to Home Assistant, no controllable devices found yet.</div>`;
        return;
      }
      $("haEntities").innerHTML = list.map((e) => {
        let btns = "";
        if (e.domain === "cover") {
          btns = `<button class="btn btn-sm" data-ha-act="open" data-ha-id="${escapeHtml(e.entity_id)}">Open</button>
                  <button class="btn btn-sm" data-ha-act="close" data-ha-id="${escapeHtml(e.entity_id)}">Close</button>
                  <button class="btn btn-sm" data-ha-act="stop" data-ha-id="${escapeHtml(e.entity_id)}">Stop</button>`;
        } else if (e.domain === "vacuum") {
          btns = `<button class="btn btn-sm btn-primary" data-ha-act="start" data-ha-id="${escapeHtml(e.entity_id)}">Start</button>
                  <button class="btn btn-sm" data-ha-act="return_to_base" data-ha-id="${escapeHtml(e.entity_id)}">Dock</button>`;
        } else {
          btns = `<button class="btn btn-sm btn-primary" data-ha-act="turn_on" data-ha-id="${escapeHtml(e.entity_id)}">On</button>
                  <button class="btn btn-sm" data-ha-act="turn_off" data-ha-id="${escapeHtml(e.entity_id)}">Off</button>
                  <button class="btn btn-sm" data-ha-act="toggle" data-ha-id="${escapeHtml(e.entity_id)}">Toggle</button>`;
        }
        return `<div class="ha-tile">
          <div class="ha-tile-head">
            <div class="ha-tile-name" title="${escapeHtml(e.friendly_name || e.entity_id)}">${escapeHtml(e.friendly_name || e.entity_id)}</div>
            <div class="ha-tile-state">${escapeHtml(e.state)}</div>
          </div>
          <div class="ha-tile-id">${escapeHtml(e.entity_id)}</div>
          <div class="btn-row">${btns}</div>
        </div>`;
      }).join("");
      $("haEntities").querySelectorAll("[data-ha-act]").forEach((btn) => {
        btn.addEventListener("click", async () => {
          const entity_id = btn.getAttribute("data-ha-id");
          const action = btn.getAttribute("data-ha-act");
          setStatus("haStatus", `Calling ${action} on ${entity_id}…`);
          try {
            await api("/api-sdk/ha_service", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ entity_id, action }),
            });
            setStatus("haStatus", `OK: ${action} → ${entity_id}`);
            setTimeout(loadHAEntities, 800);
          } catch (err) {
            setStatus("haStatus", `Error: ${err.message}`, true);
          }
        });
      });
    } catch (err) {
      setStatus("haStatus", `HA error: ${err.message}`, true);
    }
  }

  $("btnRefreshHA").addEventListener("click", loadHAEntities);
  $("btnSaveHA").addEventListener("click", async () => {
    setStatus("haStatus", "Saving & testing Home Assistant connection…");
    try {
      const res = await api("/api-sdk/ha_config", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ url: $("haURL").value.trim(), token: $("haToken").value.trim() }),
      });
      $("haToken").value = "";
      if (res.connection_error) {
        setStatus("haStatus", `Saved, but connection failed: ${res.connection_error}`, true);
      } else {
        setStatus("haStatus", `Connected! (${res.connection?.controllable_entities ?? 0} controllable devices found)`);
        loadHAEntities();
      }
      loadOverview();
    } catch (err) {
      setStatus("haStatus", `Error: ${err.message}`, true);
    }
  });
  $("btnTestWebhook").addEventListener("click", async () => {
    setStatus("haStatus", "Sending test HA → Vector alert webhook…");
    try {
      const res = await api("/api-sdk/ha_webhook", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ serial: activeSerial, action: "alert", level: 0, message: "Home Assistant webhook connected!" }),
      });
      setStatus("haStatus", `Webhook OK: ${res.robot_response || res.action}`);
    } catch (err) {
      setStatus("haStatus", `Webhook error: ${err.message}`, true);
    }
  });

  $("btnRefreshLLM").addEventListener("click", loadLLMModels);
  $("btnSyncAE").addEventListener("click", async () => {
    setStatus("llmStatus", "Syncing wire-pod to live ae.local model…");
    try {
      const res = await api("/api-sdk/llm_switch", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "sync_ae" }),
      });
      setStatus("llmStatus", res.message || `Synced to ${res.model}`);
      loadLLMModels();
      loadOverview();
    } catch (err) {
      setStatus("llmStatus", `Sync error: ${err.message}`, true);
    }
  });
  $("btnResetLLMDefaults").addEventListener("click", async () => {
    setStatus("llmStatus", "Resetting endpoint & reasoning profiles to ae.local server defaults…");
    try {
      const res = await api("/api-sdk/llm_switch", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "reset_defaults" }),
      });
      setStatus("llmStatus", res.message || "Reset to server defaults");
      loadLLMModels();
      loadOverview();
    } catch (err) {
      setStatus("llmStatus", `Reset error: ${err.message}`, true);
    }
  });
  $("btnSaveProfiles").addEventListener("click", async () => {
    setStatus("llmStatus", "Saving reasoning effort profiles…");
    try {
      const cur = await api("/api-sdk/agent_config");
      const norm = (v) => (v === "server" ? "" : v);
      cur.profiles.fast.reasoning_effort = norm($("profFast").value);
      cur.profiles.deep.reasoning_effort = norm($("profDeep").value);
      cur.profiles.vision.reasoning_effort = norm($("profVision").value);
      cur.profiles.fast.temperature = 0;
      cur.profiles.deep.temperature = 0;
      cur.profiles.vision.temperature = 0;
      await api("/api-sdk/agent_config", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(cur),
      });
      setStatus("llmStatus", `Saved reasoning efforts: fast=${$("profFast").value}, deep=${$("profDeep").value}, vision=${$("profVision").value} (server sampling active)`);
    } catch (err) {
      setStatus("llmStatus", `Profile error: ${err.message}`, true);
    }
  });
  $("btnApplyCustomLLM").addEventListener("click", async () => {
    const endpoint = $("customLLMEndpoint").value.trim();
    const model = $("customLLMModel").value.trim();
    if (!model) return;
    setStatus("llmStatus", `Applying custom model ${model}…`);
    try {
      const res = await api("/api-sdk/llm_switch", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ endpoint, model }),
      });
      setStatus("llmStatus", res.message || `Updated model to ${model}`);
      loadLLMModels();
      loadOverview();
    } catch (err) {
      setStatus("llmStatus", `Custom model error: ${err.message}`, true);
    }
  });

  // Initial load + periodic refresh
  loadOverview().then(() => { loadMemories(); loadHAEntities(); loadLLMModels(); });
  setInterval(loadOverview, 12000);
})();
