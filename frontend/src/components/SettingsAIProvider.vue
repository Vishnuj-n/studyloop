<template>
  <article class="panel form-grid">
    <div style="display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px;">
      <h2 style="margin: 0;">AI Provider</h2>
      <span class="global-badge"><BaseIcon name="globe" size="12" /> Global</span>
    </div>
    <p class="hint" style="margin-top: -4px; margin-bottom: 8px">
      Provider settings are saved in SQLite. API keys are saved in the OS credential manager through
      the backend.
    </p>

    <div class="form-group">
      <label for="settings-llm-provider">Provider</label>
      <select
        id="settings-llm-provider"
        v-model="llmSettings.fast.provider"
        :disabled="disabled"
        @change="$emit('apply-preset', 'fast')"
      >
        <option value="gemini">Google Gemini (AI Studio)</option>
        <option value="groq">Groq</option>
        <option value="openai">ChatGPT / OpenAI</option>
        <option value="openrouter">OpenRouter</option>
        <option value="custom">Custom OpenAI-compatible</option>
      </select>
    </div>

    <div v-if="llmSettings.fast.provider === 'custom'" class="form-group">
      <label for="settings-llm-base-url">Base URL</label>
      <input
        id="settings-llm-base-url"
        v-model="llmSettings.fast.base_url"
        type="url"
        placeholder="e.g. http://localhost:11434/v1"
        :disabled="disabled"
      />
      <p class="hint">
        OpenAI-compatible endpoint URL (e.g. Ollama, LM Studio, or self-hosted proxy).
      </p>
    </div>

    <div class="form-group">
      <label for="settings-llm-model">Fast Model</label>
      <input
        id="settings-llm-model"
        v-model="llmSettings.fast.model"
        type="text"
        :disabled="disabled"
      />
      <p class="hint">Used for quizzes, flashcards, short scoring, and small reader help.</p>
    </div>

    <div class="form-group">
      <label for="settings-llm-key">Fast API Key</label>
      <input
        id="settings-llm-key"
        :value="llmFastKey"
        type="password"
        placeholder="Leave blank to keep existing key"
        :disabled="disabled"
        @input="$emit('update:llmFastKey', $event.target.value)"
      />
      <p class="hint">
        {{
          llmSettings.fast.has_api_key
            ? 'A fast-tier key is stored.'
            : 'No fast-tier key stored yet.'
        }}
      </p>
      <p class="hint">
        Get free key:
        <a href="#" @click.prevent="openExternalLink('https://aistudio.google.com/app/apikey')">Google AI Studio ↗</a> ·
        <a href="#" @click.prevent="openExternalLink('https://console.groq.com/keys')">Groq ↗</a> ·
        <a href="#" @click.prevent="openExternalLink('https://openrouter.ai/keys')">OpenRouter ↗</a>
      </p>
      <div class="test-conn-row">
        <button
          type="button"
          class="test-btn"
          :disabled="disabled || testingFast"
          @click="testFastConnection"
        >
          {{ testingFast ? 'Testing...' : 'Test Connection' }}
        </button>
        <button
          type="button"
          class="test-btn"
          :disabled="disabled || testingFastLimits"
          @click="testFastLimits"
        >
          {{ testingFastLimits ? 'Testing Limits...' : 'Test Limits' }}
        </button>
        <span v-if="fastResult" :class="['test-result', fastResult.ok ? 'success' : 'error']">
          <BaseIcon :name="fastResult.ok ? 'check' : 'x'" size="13" />
          <span>{{ fastResult.ok ? (fastResult.status || 'Connected successfully') : fastResult.error }}</span>
        </span>
      </div>
    </div>

    <div class="form-group">
      <label for="settings-llm-max-input">AI Context Limit (Tokens)</label>
      <div class="preset-chips-row" role="group" aria-label="AI context limit presets">
        <button
          v-for="preset in tokenPresets"
          :key="preset.tokens"
          type="button"
          class="preset-chip"
          :class="{ active: (Number(llmSettings.fast.max_input_tokens) || 4000) === preset.tokens }"
          :disabled="disabled"
          @click="llmSettings.fast.max_input_tokens = preset.tokens"
        >
          {{ preset.label }}
        </button>
      </div>
      <input
        id="settings-llm-max-input"
        v-model.number="llmSettings.fast.max_input_tokens"
        type="number"
        placeholder="4000 (Default)"
        min="500"
        :disabled="disabled"
      />
      <p class="hint">How much text the AI reads per request. Keep at 4,000 for Groq/free tiers; raise to 16,000+ for Gemini or paid plans to avoid truncation.</p>
      <p v-if="hasFastTokenWarning" class="warning-hint">
        <BaseIcon name="alert-triangle" size="13" />
        <span>{{ llmSettings.fast.max_input_tokens || 4000 }} tokens may be lower than your Reading Chunk Size (~{{ Math.round((targetSessionWords || 3000) * 1.3) }} tokens for {{ targetSessionWords || 3000 }} words). Chapter text may be truncated during quizzes.</span>
      </p>
    </div>

    <SettingsToggle
      v-model="llmSettings.use_same_for_heavy"
      :disabled="disabled"
      title="Use same provider and model for heavy AI tasks"
      hint="Heavy tasks include syllabus drafting, Socratic responses, and large-context generation."
    />

    <div v-if="!llmSettings.use_same_for_heavy" class="llm-advanced">
      <div class="swap-row">
        <button
          type="button"
          class="swap-tiers-btn"
          :disabled="disabled"
          title="Instantly swap Fast tier and Heavy tier configurations"
          @click="swapFastAndHeavy"
        >
          <BaseIcon name="refresh-cw" size="13" />
          <span>Swap Fast ↔ Heavy Tiers</span>
        </button>
      </div>

      <div class="form-group">
        <label for="settings-heavy-provider">Heavy Provider</label>
        <select
          id="settings-heavy-provider"
          v-model="llmSettings.heavy.provider"
          :disabled="disabled"
          @change="$emit('apply-preset', 'heavy')"
        >
          <option value="gemini">Google Gemini (AI Studio)</option>
          <option value="groq">Groq</option>
          <option value="openai">ChatGPT / OpenAI</option>
          <option value="openrouter">OpenRouter</option>
          <option value="custom">Custom OpenAI-compatible</option>
        </select>
      </div>
      <div v-if="llmSettings.heavy.provider === 'custom'" class="form-group">
        <label for="settings-heavy-base-url">Heavy Base URL</label>
        <input
          id="settings-heavy-base-url"
          v-model="llmSettings.heavy.base_url"
          type="url"
          placeholder="e.g. http://localhost:11434/v1"
          :disabled="disabled"
        />
        <p class="hint">
          OpenAI-compatible endpoint URL for heavy tasks.
        </p>
      </div>
      <div class="form-group">
        <label for="settings-heavy-model">Heavy Model</label>
        <input
          id="settings-heavy-model"
          v-model="llmSettings.heavy.model"
          type="text"
          :disabled="disabled"
        />
      </div>
      <div class="form-group">
        <label for="settings-heavy-key">Heavy API Key</label>
        <input
          id="settings-heavy-key"
          :value="llmHeavyKey"
          type="password"
          placeholder="Leave blank to keep existing key"
          :disabled="disabled"
          @input="$emit('update:llmHeavyKey', $event.target.value)"
        />
        <p class="hint">
          {{
            llmSettings.heavy.has_api_key
              ? 'A heavy-tier key is stored.'
              : 'No heavy-tier key stored yet.'
          }}
        </p>
        <p class="hint">
          Get free key:
          <a href="#" @click.prevent="openExternalLink('https://aistudio.google.com/app/apikey')">Google AI Studio (Recommended Heavy) ↗</a> ·
          <a href="#" @click.prevent="openExternalLink('https://openrouter.ai/keys')">OpenRouter ↗</a>
        </p>
        <div class="test-conn-row">
          <button
            type="button"
            class="test-btn"
            :disabled="disabled || testingHeavy"
            @click="testHeavyConnection"
          >
            {{ testingHeavy ? 'Testing Heavy Connection...' : 'Test Heavy Connection' }}
          </button>
          <button
            type="button"
            class="test-btn"
            :disabled="disabled || testingHeavyLimits"
            @click="testHeavyLimits"
          >
            {{ testingHeavyLimits ? 'Testing Limits...' : 'Test Heavy Limits' }}
          </button>
          <span v-if="heavyResult" :class="['test-result', heavyResult.ok ? 'success' : 'error']">
            <BaseIcon :name="heavyResult.ok ? 'check' : 'x'" size="13" />
            <span>{{ heavyResult.ok ? (heavyResult.status || 'Connected successfully') : heavyResult.error }}</span>
          </span>
        </div>
      </div>
      <div class="form-group">
        <label for="settings-heavy-max-input">Heavy AI Context Limit (Tokens)</label>
        <input
          id="settings-heavy-max-input"
          v-model.number="llmSettings.heavy.max_input_tokens"
          type="number"
          placeholder="4000 (Default)"
          min="500"
          :disabled="disabled"
        />
        <p class="hint">Token budget per request for heavy tasks (Socratic tutor, syllabus drafting, large context).</p>
      </div>
    </div>

    <div v-if="settings && !llmSettings.use_same_for_heavy" class="form-group" style="margin-top: 16px;">
      <label for="settings-rate-limit-strategy">Rate Limit Protection</label>
      <select
        id="settings-rate-limit-strategy"
        v-model="settings.rate_limit_strategy"
        :disabled="disabled"
      >
        <option value="STANDARD">Standard (Auto-cooldown on rate limit)</option>
        <option value="PACED">Paced Smoothing (Switch to Heavy if Fast used within 60s)</option>
      </select>
      <p class="hint">
        {{
          settings.rate_limit_strategy === 'PACED'
            ? 'Automatically routes follow-up requests to your Heavy provider if Fast was used in the last 60s, preventing free-tier rate-limit spikes.'
            : 'Uses your Fast tier until a rate-limit (429) triggers an automatic 45-second cooldown.'
        }}
      </p>
    </div>

    <div class="button-row">
      <button type="button" class="sync-btn" :disabled="disabled" @click="$emit('remove-keys')">
        Remove Stored Keys
      </button>
    </div>
  </article>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import BaseIcon from './BaseIcon.vue'
import SettingsToggle from './SettingsToggle.vue'
import { openURLInBrowser, testLLMConnection, testLLMLimits } from '../services/appApi'

const props = defineProps({
  llmSettings: { type: Object, required: true },
  llmFastKey: { type: String, required: true },
  llmHeavyKey: { type: String, required: true },
  settings: { type: Object, default: () => null },
  targetSessionWords: { type: Number, default: 3000 },
  disabled: { type: Boolean, default: false },
})

const testingFast = ref(false)
const fastResult = ref(null)
const testingHeavy = ref(false)
const heavyResult = ref(null)
const testingFastLimits = ref(false)
const testingHeavyLimits = ref(false)
const fastRevision = ref(0)
const heavyRevision = ref(0)

const tokenPresets = [
  { label: '4,000 (Free Tier Safe)', tokens: 4000 },
  { label: '16,000 (Standard)', tokens: 16000 },
  { label: '64,000 (Long Context)', tokens: 64000 },
]

watch(
  () => [
    props.llmSettings?.fast?.provider,
    props.llmSettings?.fast?.base_url,
    props.llmSettings?.fast?.model,
    props.llmFastKey,
  ],
  () => {
    fastRevision.value++
    fastResult.value = null
  },
  { deep: true }
)

watch(
  () => [
    props.llmSettings?.heavy?.provider,
    props.llmSettings?.heavy?.base_url,
    props.llmSettings?.heavy?.model,
    props.llmHeavyKey,
  ],
  () => {
    heavyRevision.value++
    heavyResult.value = null
  },
  { deep: true }
)

const hasFastTokenWarning = computed(() => {
  const words = Number(props.targetSessionWords) || 3000
  const maxTokens = Number(props.llmSettings?.fast?.max_input_tokens) || 4000
  return words * 1.3 > maxTokens
})

const emit = defineEmits(['apply-preset', 'remove-keys', 'update:llmFastKey', 'update:llmHeavyKey'])

function swapFastAndHeavy() {
  if (props.llmSettings?.use_same_for_heavy) return
  if (!props.llmSettings?.fast || !props.llmSettings?.heavy) return

  const fastProvider = props.llmSettings.fast.provider
  const fastBaseUrl = props.llmSettings.fast.base_url
  const fastModel = props.llmSettings.fast.model
  const fastMaxTokens = props.llmSettings.fast.max_input_tokens
  const fastHasKey = props.llmSettings.fast.has_api_key

  props.llmSettings.fast.provider = props.llmSettings.heavy.provider
  props.llmSettings.fast.base_url = props.llmSettings.heavy.base_url
  props.llmSettings.fast.model = props.llmSettings.heavy.model
  props.llmSettings.fast.max_input_tokens = props.llmSettings.heavy.max_input_tokens
  props.llmSettings.fast.has_api_key = props.llmSettings.heavy.has_api_key

  props.llmSettings.heavy.provider = fastProvider
  props.llmSettings.heavy.base_url = fastBaseUrl
  props.llmSettings.heavy.model = fastModel
  props.llmSettings.heavy.max_input_tokens = fastMaxTokens
  props.llmSettings.heavy.has_api_key = fastHasKey

  const prevFastKey = props.llmFastKey
  emit('update:llmFastKey', props.llmHeavyKey)
  emit('update:llmHeavyKey', prevFastKey)
}

async function openExternalLink(url) {
  try {
    await openURLInBrowser(url)
  } catch {
    window.open(url, '_blank', 'noopener,noreferrer')
  }
}

async function testFastConnection() {
  testingFast.value = true
  fastResult.value = null
  const reqRev = fastRevision.value
  try {
    const res = await testLLMConnection(
      'fast',
      props.llmSettings?.fast?.provider,
      props.llmSettings?.fast?.base_url,
      props.llmSettings?.fast?.model,
      props.llmFastKey
    )
    if (reqRev === fastRevision.value) {
      fastResult.value = res
    }
  } catch (err) {
    if (reqRev === fastRevision.value) {
      fastResult.value = { error: err.message || 'Connection test failed' }
    }
  } finally {
    if (reqRev === fastRevision.value) {
      testingFast.value = false
    }
  }
}

async function testFastLimits() {
  testingFastLimits.value = true
  fastResult.value = null
  const reqRev = fastRevision.value
  try {
    const res = await testLLMLimits(
      'fast',
      props.llmSettings?.fast?.provider,
      props.llmSettings?.fast?.base_url,
      props.llmSettings?.fast?.model,
      props.llmFastKey,
      props.llmSettings?.fast?.max_input_tokens || 4000
    )
    if (reqRev === fastRevision.value) {
      fastResult.value = res
    }
  } catch (err) {
    if (reqRev === fastRevision.value) {
      fastResult.value = { error: err.message || 'Limits test failed' }
    }
  } finally {
    if (reqRev === fastRevision.value) {
      testingFastLimits.value = false
    }
  }
}

async function testHeavyConnection() {
  testingHeavy.value = true
  heavyResult.value = null
  const reqRev = heavyRevision.value
  try {
    const res = await testLLMConnection(
      'heavy',
      props.llmSettings?.heavy?.provider,
      props.llmSettings?.heavy?.base_url,
      props.llmSettings?.heavy?.model,
      props.llmHeavyKey
    )
    if (reqRev === heavyRevision.value) {
      heavyResult.value = res
    }
  } catch (err) {
    if (reqRev === heavyRevision.value) {
      heavyResult.value = { error: err.message || 'Connection test failed' }
    }
  } finally {
    if (reqRev === heavyRevision.value) {
      testingHeavy.value = false
    }
  }
}

async function testHeavyLimits() {
  testingHeavyLimits.value = true
  heavyResult.value = null
  const reqRev = heavyRevision.value
  try {
    const res = await testLLMLimits(
      'heavy',
      props.llmSettings?.heavy?.provider,
      props.llmSettings?.heavy?.base_url,
      props.llmSettings?.heavy?.model,
      props.llmHeavyKey,
      props.llmSettings?.heavy?.max_input_tokens || 4000
    )
    if (reqRev === heavyRevision.value) {
      heavyResult.value = res
    }
  } catch (err) {
    if (reqRev === heavyRevision.value) {
      heavyResult.value = { error: err.message || 'Limits test failed' }
    }
  } finally {
    if (reqRev === heavyRevision.value) {
      testingHeavyLimits.value = false
    }
  }
}
</script>

<style scoped>
label {
  font-weight: 600;
  font-size: 14px;
  color: var(--on-surface);
}

input[type='text'],
input[type='url'],
input[type='password'],
input[type='number'],
select {
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  background: var(--surface-container-low);
  color: var(--on-surface);
  padding: 12px 14px;
  font-size: 14px;
  font-family: inherit;
  transition:
    border-color 0.2s ease,
    box-shadow 0.2s ease;
}

input:focus,
select:focus {
  border-color: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 15%, transparent);
  outline: none;
}

.hint {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--muted-text);
  line-height: 1.4;
}

.hint a {
  color: var(--primary);
  text-decoration: none;
  font-weight: 500;
}

.hint a:hover {
  text-decoration: underline;
}

.warning-hint {
  margin: 6px 0 0;
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: 12px;
  color: var(--warning, #f59e0b);
  line-height: 1.4;
  font-weight: 500;
}

.form-grid {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

h2 {
  font-size: 20px;
  margin: 0 0 16px;
  font-weight: 700;
}

.panel {
  background: var(--surface-container-lowest);
  border-radius: 16px;
  padding: 28px;
  border: 1px solid var(--outline-variant);
  box-shadow: 0 4px 20px color-mix(in srgb, var(--on-surface) 3%, transparent);
}

.llm-advanced {
  display: flex;
  flex-direction: column;
  gap: 24px;
  padding-top: 8px;
  border-top: 1px solid var(--outline-variant);
}

.swap-row {
  display: flex;
  justify-content: flex-end;
  margin-bottom: -8px;
}

.swap-tiers-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  background: var(--surface-container);
  border: 1px solid var(--outline-variant);
  color: var(--primary);
  font-size: 12px;
  font-weight: 600;
  padding: 6px 12px;
  border-radius: 8px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.swap-tiers-btn:hover:not(:disabled) {
  background: var(--surface-container-high);
  border-color: var(--primary);
  transform: translateY(-1px);
}

.swap-tiers-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.button-row {
  display: flex;
  gap: 12px;
}

.sync-btn {
  border: none;
  border-radius: 12px;
  padding: 12px 24px;
  color: var(--primary);
  font-weight: 700;
  background: var(--surface-container-highest);
  cursor: pointer;
  transition: all 0.2s ease;
}

.sync-btn:hover {
  background: var(--surface-container-low);
}

.sync-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.test-conn-row {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 10px;
  flex-wrap: wrap;
}

.test-btn {
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  padding: 8px 16px;
  font-size: 13px;
  font-weight: 600;
  background: var(--surface-container);
  color: var(--on-surface);
  cursor: pointer;
  transition: all 0.2s ease;
}

.test-btn:hover:not(:disabled) {
  background: var(--surface-container-highest);
  border-color: var(--primary);
}

.test-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.test-result {
  font-size: 13px;
  font-weight: 600;
}

.test-result.success {
  color: #10b981;
}

.test-result.error {
  color: #ef4444;
}
</style>
