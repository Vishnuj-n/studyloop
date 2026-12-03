<template>
  <div class="settings-extensions-container">
    <!-- AI Audio Overview -->
    <article class="panel form-grid">
      <div class="card-header-row">
        <div class="title-with-tag">
          <h2 style="margin: 0;">AI Audio Overview (Edge-TTS)</h2>
          <span class="benefit-tag learning-tag">Improves Learning</span>
        </div>
        <span class="global-badge"><BaseIcon name="globe" size="12" /> Global</span>
      </div>
      <p class="hint card-intro">Turns reading chapters into spoken podcast summaries for hands-free review.</p>
      <div class="form-group">
        <label for="audio-voice">Voice Persona</label>
        <select
          id="audio-voice"
          v-model="audioVoice"
          class="setting-select"
          :disabled="disabled"
        >
          <option value="en-US-ChristopherNeural">Christopher (Narrator Male)</option>
          <option value="en-US-JennyNeural">Jenny (Engaging Female)</option>
          <option value="en-US-GuyNeural">Guy (Casual Male)</option>
          <option value="en-GB-SoniaNeural">Sonia (British Female)</option>
          <option value="en-US-AriaNeural">Aria (Expressive Female)</option>
          <option value="en-US-EricNeural">Eric (Dynamic Male)</option>
        </select>
        <p class="hint">Edge-TTS neural voice used for podcast summaries.</p>
      </div>

      <div class="form-group">
        <label for="audio-speed">Speech Pace</label>
        <select
          id="audio-speed"
          v-model.number="audioSpeed"
          class="setting-select"
          :disabled="disabled"
        >
          <option :value="0.85">0.85x (Slow)</option>
          <option :value="1.0">1.0x (Normal)</option>
          <option :value="1.25">1.25x (Study Pace)</option>
          <option :value="1.5">1.5x (Fast)</option>
          <option :value="1.75">1.75x (Speed Study)</option>
        </select>
        <p class="hint">Default playback tempo for new audio overviews.</p>
      </div>
    </article>

    <!-- Prompt & Context Compressor -->
    <article class="panel form-grid">
      <div class="card-header-row">
        <div class="title-with-tag">
          <h2 style="margin: 0;">Smart Text Compressor (LLMLingua-2)</h2>
          <span class="benefit-tag cost-tag">Saves Cost</span>
        </div>
        <span class="global-badge"><BaseIcon name="globe" size="12" /> Global</span>
      </div>
      <p class="hint card-intro">Shrinks long textbook passages locally before sending them to the AI, cutting token usage and API costs.</p>
      <div class="form-group">
        <label for="compressor-mode">When to Compress</label>
        <select
          id="compressor-mode"
          v-model="compressorMode"
          class="setting-select"
          :disabled="disabled"
        >
          <option value="OVER_LIMIT">Only When Needed (Recommended — compresses if text exceeds limit)</option>
          <option value="ALWAYS">Always Compress (Maximum cost savings on every chunk)</option>
          <option value="DISABLED">Off (Send full raw text)</option>
        </select>
        <p v-if="compressorMode === 'OVER_LIMIT'" class="hint">
           <strong>Only When Needed:</strong> Automatically shrinks notes only when they exceed your session budget or 70% of your AI Context Limit.
        </p>
        <p v-else-if="compressorMode === 'ALWAYS'" class="hint">
           <strong>Always Compress:</strong> Shrinks all study chunks (≥ 25 words) to your selected compression level before calling the AI.
        </p>
        <p v-else class="hint">
           <strong>Off:</strong> Raw notes and textbook excerpts are sent directly to the AI without compression.
        </p>
      </div>

      <div v-if="compressorMode !== 'DISABLED'" class="form-group">
        <label for="compressor-rate">Compression Strength</label>
        <select
          id="compressor-rate"
          v-model.number="compressorRate"
          class="setting-select"
          :disabled="disabled"
        >
          <option :value="0.80">Light — Keep 80% (~20% cost savings, best detail)</option>
          <option :value="0.70">Balanced — Keep 70% (~30% cost savings)</option>
          <option :value="0.60">Strong — Keep 60% (~40% cost savings)</option>
          <option :value="0.50">Maximum — Keep 50% (~50% cost savings, most compact)</option>
        </select>
        <p class="hint">Removes filler words while keeping key concepts, formulas, and entities intact.</p>
      </div>

      <div v-if="configError" class="error-banner">
        {{ configError }}
      </div>
    </article>

    <!-- Text Simplifier -->
    <article class="panel form-grid">
      <div class="card-header-row">
        <div class="title-with-tag">
          <h2 style="margin: 0;">Text Simplifier</h2>
          <span class="benefit-tag learning-tag">Improves Learning</span>
        </div>
        <span class="global-badge"><BaseIcon name="globe" size="12" /> Global</span>
      </div>
      <div class="form-group">
        <label for="simplifier-level">Target Comprehension Level</label>
        <select
          id="simplifier-level"
          v-model="simplifierLevel"
          class="setting-select"
          :disabled="disabled"
        >
          <option value="eli5">ELI5 (Explain Like I'm 5 - Ultra simple, fun analogies &amp; basic concepts)</option>
          <option value="very_simple">Very Simple (Everyday language, short sentences &amp; analogies)</option>
          <option value="simple">Simple (Clear, straightforward language with core terms)</option>
          <option value="academic">Academic (Precise terminology, definitions &amp; distinctions)</option>
          <option value="summary">Summary (Essential ideas, arguments &amp; key conclusions)</option>
        </select>
        <p class="hint">Rewrites dense textbooks to match your target comprehension level.</p>
      </div>
    </article>

    <!-- YouTube & Video Ingestion -->
    <article class="panel form-grid">
      <div class="card-header-row">
        <div class="title-with-tag">
          <h2 style="margin: 0;">YouTube Ingestion &amp; Video Playback</h2>
          <span class="benefit-tag learning-tag">Improves Learning</span>
        </div>
        <span class="global-badge"><BaseIcon name="globe" size="12" /> Global</span>
      </div>

      <div class="form-group checkbox-group">
        <label class="checkbox-label">
          <input
            v-model="youtubeAutoDownload"
            type="checkbox"
            :disabled="disabled"
          />
          <span>Auto-download video for offline study</span>
        </label>
        <p class="hint">Streams immediately on import, then caches a local copy in the background for zero-buffering offline playback.</p>
      </div>

      <div v-if="youtubeAutoDownload" class="form-group">
        <label for="youtube-quality">Video Download Quality</label>
        <select
          id="youtube-quality"
          v-model="youtubeQuality"
          class="setting-select"
          :disabled="disabled"
        >
          <option value="max">Max / Best (Up to 4K / 2160p)</option>
          <option value="1440p">1440p (2K Quad HD)</option>
          <option value="1080p">1080p (Full HD)</option>
          <option value="720p">720p (Recommended - Fast download &amp; compact size)</option>
          <option value="480p">480p (Low bandwidth)</option>
        </select>
      </div>

      <div v-if="configError" class="error-banner">
        {{ configError }}
      </div>
    </article>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import BaseIcon from './BaseIcon.vue'
import { useExtensions } from '../composables/useExtensions'

defineProps({
  disabled: {
    type: Boolean,
    default: false,
  },
})

const { extensionConfig, configError, setExtensionSetting } = useExtensions()

const audioVoice = computed({
  get: () => extensionConfig.value?.audio_overview?.voice || 'en-US-ChristopherNeural',
  set: (val) => setExtensionSetting('audio_overview', 'voice', val),
})

const audioSpeed = computed({
  get: () => extensionConfig.value?.audio_overview?.speed || 1.0,
  set: (val) => setExtensionSetting('audio_overview', 'speed', Number(val)),
})

const simplifierLevel = computed({
  get: () => extensionConfig.value?.text_simplifier?.level || 'simple',
  set: (val) => setExtensionSetting('text_simplifier', 'level', val),
})

const compressorMode = computed({
  get: () => extensionConfig.value?.prompt_compressor?.mode || 'OVER_LIMIT',
  set: (val) => { setExtensionSetting('prompt_compressor', 'mode', val).catch(() => {}) },
})

const compressorRate = computed({
  get: () => extensionConfig.value?.prompt_compressor?.rate ?? 0.80,
  set: (val) => { setExtensionSetting('prompt_compressor', 'rate', Number(val)).catch(() => {}) },
})

const youtubeAutoDownload = computed({
  get: () => Boolean(extensionConfig.value?.youtube?.auto_download),
  set: (val) => {
    console.log('[SettingsExtensions] Setting youtube.auto_download:', val)
    return setExtensionSetting('youtube', 'auto_download', Boolean(val))
  },
})

const youtubeQuality = computed({
  get: () => extensionConfig.value?.youtube?.download_quality || '720p',
  set: (val) => {
    console.log('[SettingsExtensions] Setting youtube.download_quality:', val)
    return setExtensionSetting('youtube', 'download_quality', val)
  },
})
</script>

<style scoped>
.settings-extensions-container {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.panel {
  border: 1px solid var(--outline-variant);
  border-radius: 16px;
  background: var(--surface-container-lowest, transparent);
  padding: 24px;
}

h2 {
  font-size: 20px;
  margin: 0 0 16px;
  font-weight: 700;
  color: var(--on-surface);
}

.form-grid {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.form-group {
  display: flex;
  flex-direction: column;
}

.checkbox-group {
  margin-top: 4px;
}

.checkbox-label {
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
  font-size: 14px;
  font-weight: 600;
  color: var(--on-surface);
  user-select: none;
}

.checkbox-label input[type="checkbox"] {
  width: 18px;
  height: 18px;
  cursor: pointer;
  accent-color: var(--primary);
}

label {
  font-weight: 600;
  font-size: 14px;
  color: var(--on-surface);
  margin-bottom: 6px;
}

select {
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  background: var(--surface-container-low);
  color: var(--on-surface);
  padding: 12px 14px;
  font-size: 14px;
  font-family: inherit;
  width: 100%;
  box-sizing: border-box;
  transition: border-color 0.2s ease, box-shadow 0.2s ease;
}

select:focus {
  border-color: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 15%, transparent);
  outline: none;
}

.hint {
  margin: 6px 0 0;
  font-size: 12px;
  color: var(--muted-text);
  line-height: 1.4;
}

.error-banner {
  color: #ef4444;
  font-size: 13px;
  font-weight: 600;
  padding: 8px 12px;
  border-radius: 8px;
  background: color-mix(in srgb, #ef4444 10%, transparent);
  border: 1px solid var(--outline-variant);
}

.card-header-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.card-intro {
  margin-top: -10px;
}
</style>

