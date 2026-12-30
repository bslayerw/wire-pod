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
      $("tWhisper").textContent = d.whisper_online ? "ACTIVE :8178" : "OFFLINE";
      $("tWhisper").className = `pill-val ${d.whisper_online ? "ok" : "warn"}`;

      if (d.tts_config) {
        $("tVoice").textContent = d.tts_config.provider === "vector"
          ? "vector"
          : `${d.tts_config.provider}:${d.tts_config.voice || "default"}`;
        if (document.activeElement !== $("ttsProvider")) $("ttsProvider").value = d.tts_config.provider || "vector";
        if (document.activeElement !== $("ttsVoice")) $("ttsVoice").value = d.tts_config.voice || "";
      }

      $("tTriggers").textContent = d.has_custom_triggers ? "LOADED" : "NOT DEPLOYED";
      $("tTriggers").className = `pill-val ${d.has_custom_triggers ? "ok" : "warn"}`;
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

      if (d.has_last_vision) {
        refreshVisionImage(d.last_vision_mtime);
      }

      renderProfiles(d.agent_config);
    } catch (err) {
      $("robotIdentity").textContent = `Overview error: ${err.message}`;
    }
  }

  function renderProfiles(cfg) {
    const el = $("profileList");
    if (!cfg || !cfg.profiles) {
      el.innerHTML = `<div class="muted">No router profiles loaded.</div>`;
      return;
    }
    el.innerHTML = Object.entries(cfg.profiles).map(([name, p]) => {
      const isDef = cfg.default_profile === name;
      return `<div class="profile-row">
        <div><strong>${escapeHtml(name)}</strong> ${isDef ? `<span class="badge">default</span>` : ""}</div>
        <div class="mono muted">${escapeHtml(p.model || "")} · reasoning:${escapeHtml(p.reasoning_effort || "default")}</div>
      </div>`;
    }).join("");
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

  $("btnSaveTTS").addEventListener("click", async () => {
    setStatus("ttsStatus", "Saving TTS voice…");
    try {
      const res = await api("/api-sdk/tts_config", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ provider: $("ttsProvider").value, voice: $("ttsVoice").value.trim() }),
      });
      setStatus("ttsStatus", `Saved TTS: ${res.provider} (${res.voice || "default"})`);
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

  // Initial load + periodic refresh
  loadOverview().then(loadMemories);
  setInterval(loadOverview, 12000);
})();
