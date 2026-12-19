<template>
  <div class="settings-rag-container">
    <!-- Local AI Retrieval (RAG) -->
    <article class="panel form-grid">
      <div class="panel-header-row">
        <div>
          <div class="title-with-tag">
            <h2>Smart Textbook Search (Local AI)</h2>
            <span class="benefit-tag learning-tag">Improves Learning</span>
            <span class="benefit-tag cost-tag">Saves Cost</span>
          </div>
          <p class="hint">
            Searches your uploaded books offline so the AI gives accurate, page-cited answers without reading entire chapters.
          </p>
        </div>
        <div class="panel-header-actions">
          <div
            v-if="isSettingUpRag"
            class="rag-status-badge status-setting-up"
            title="Local search index initialization is in progress"
          >
            <span class="status-dot pulse"></span>
            <span>Setting Up{{ ragStatus ? ` (${ragStatus})` : '...' }}</span>
          </div>
          <div
            v-else-if="settings.rag_enabled"
            class="rag-status-badge status-ready"
            title="Local search index loaded and ready"
          >
            <span class="status-dot active"></span>
            <span>Ready</span>
          </div>
          <div
            v-else
            class="rag-status-badge status-dormant"
            title="Smart textbook search is currently off"
          >
            <span class="status-dot"></span>
            <span>Off</span>
          </div>

          <button
            v-if="settings.rag_enabled"
            type="button"
            class="rag-setup-trigger-btn"
            :disabled="disabled || isSettingUpRag"
            @click="$emit('open-setup')"
          >
            <BaseIcon name="refresh-cw" size="12" />
            <span>Re-index / Setup</span>
          </button>
        </div>
      </div>

      <SettingsToggle
        :model-value="settings.rag_enabled"
        :disabled="disabled"
        title="Enable Smart Textbook Search"
        hint="Keeps local textbook search ready in memory for fast, accurate Q&A. Turn off to free RAM."
        @update:model-value="$emit('rag-toggle', $event)"
      />

      <!-- Sub-settings for RAG Scopes -->
      <!-- ponytail: native <details> instead of JS toggle state -->
      <details v-if="settings.rag_enabled" class="settings-details">
        <summary>
          Where search is enabled ({{ [settings.rag_notebook_chapter, settings.rag_entire_notebook, settings.rag_queue_study].filter(Boolean).length }}/3 active)
        </summary>
        <div class="rag-sub-settings" style="margin-top: 10px;">
          <h4 class="sub-heading">Search Scopes</h4>
          <SettingsToggle
            v-model="settings.rag_notebook_chapter"
            :disabled="disabled"
            title="Enable Tutor from Notebook Chapters"
            hint="Allows asking the AI Tutor directly from notebook chapter details."
          />

          <SettingsToggle
            v-model="settings.rag_entire_notebook"
            :disabled="disabled"
            title="Enable Search Across Entire Book"
            hint="Allows searching across the whole textbook inside the Tutor interface."
          />

          <SettingsToggle
            v-model="settings.rag_queue_study"
            :disabled="disabled"
            title="Enable Tutor in Study Sessions"
            hint="Shows an optional AI Tutor panel inside active reading study sessions."
          />
        </div>
      </details>
    </article>
  </div>
</template>

<script setup>
import BaseIcon from './BaseIcon.vue'
import SettingsToggle from './SettingsToggle.vue'

defineProps({
  settings: { type: Object, required: true },
  disabled: { type: Boolean, default: false },
  ragStatus: { type: String, default: '' },
  isSettingUpRag: { type: Boolean, default: false },
})

defineEmits(['rag-toggle', 'open-setup'])
</script>

<style scoped>
.settings-rag-container {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.panel {
  background: var(--surface-container-lowest);
  border-radius: 16px;
  padding: 28px;
  border: 1px solid var(--outline-variant);
  box-shadow: 0 4px 20px color-mix(in srgb, var(--on-surface) 3%, transparent);
}

.panel-header-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}

h2 {
  font-size: 20px;
  margin: 0;
  font-weight: 700;
  font-family: 'Manrope', sans-serif;
}

.sub-heading {
  font-size: 13px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--muted-text);
  margin: 0 0 6px;
}

.hint {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--muted-text);
  line-height: 1.4;
}

.form-grid {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.rag-sub-settings {
  margin-left: 20px;
  padding-left: 16px;
  border-left: 2px solid var(--outline-variant);
  display: flex;
  flex-direction: column;
  gap: 14px;
  margin-top: 4px;
}

.panel-header-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.rag-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  font-weight: 700;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--outline-variant);
  white-space: nowrap;
}

.status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--muted-text);
}

.status-ready {
  color: #10b981;
  background: color-mix(in srgb, #10b981 12%, transparent);
  border-color: color-mix(in srgb, #10b981 30%, transparent);
}

.status-ready .status-dot {
  background: #10b981;
  box-shadow: 0 0 8px rgba(16, 185, 129, 0.6);
}

.status-setting-up {
  color: #f59e0b;
  background: color-mix(in srgb, #f59e0b 12%, transparent);
  border-color: color-mix(in srgb, #f59e0b 30%, transparent);
}

.status-setting-up .status-dot {
  background: #f59e0b;
  box-shadow: 0 0 8px rgba(245, 158, 11, 0.6);
}

.status-dormant {
  color: var(--muted-text);
  background: var(--surface-container-high);
}

.status-dot.pulse {
  animation: pulseDot 1.4s infinite ease-in-out;
}

@keyframes pulseDot {
  0%, 100% {
    transform: scale(0.8);
    opacity: 0.6;
  }
  50% {
    transform: scale(1.2);
    opacity: 1;
  }
}

.rag-setup-trigger-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  font-weight: 700;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-high);
  color: var(--on-surface);
  cursor: pointer;
  transition: all 0.15s ease;
}

.rag-setup-trigger-btn:hover:not(:disabled) {
  background: var(--surface-container-highest);
  border-color: var(--primary);
  color: var(--primary);
}

.rag-setup-trigger-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
</style>
