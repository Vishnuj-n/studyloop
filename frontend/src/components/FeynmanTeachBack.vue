<template>
  <article class="question-card feynman-reflection-card">
    <div class="feynman-header">
      <span class="feynman-badge">
        <BaseIcon name="sparkles" size="14" />
        <span>{{ mode === 'feynman_only' ? 'Understanding Check' : 'Self-Explanation &bull; Optional' }}</span>
      </span>
      <span class="feynman-hint">Explain in your own words to check your mental model</span>
      <button
        v-if="mode === 'feynman_only'"
        type="button"
        class="secondary-btn switch-prompt-btn"
        :disabled="disabled"
        @click="switchPrompt"
      >
        Switch prompt
      </button>
    </div>
    <p class="question-prompt feynman-prompt">
      {{ mode === 'feynman_only' ? currentPrompt : 'What was the core insight or mechanism of this section? (2–4 sentences)' }}
    </p>
    <div class="reflection-input-shell">
      <textarea
        :value="modelValue"
        class="feynman-textarea"
        placeholder="In my own words, the key idea here is..."
        :rows="mode === 'feynman_only' ? 6 : 3"
        :disabled="disabled"
        @input="onInput"
      ></textarea>
    </div>
  </article>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import BaseIcon from './BaseIcon.vue'

const props = defineProps({
  modelValue: {
    type: String,
    default: '',
  },
  mode: {
    type: String,
    default: 'feynman',
    validator: (value) => value === 'feynman_only' || value === 'feynman',
  },
  taskId: {
    type: String,
    default: '',
  },
  disabled: {
    type: Boolean,
    default: false,
  },
})

const emit = defineEmits(['update:modelValue'])

const prompts = [
  "Assume you're teaching me this section from scratch—explain how it works in your own words.",
  'Explain the core mechanism or argument of this section as if teaching a peer.',
  'What problem does this section solve, and how does the solution work step by step?',
  'Summarize the most important concepts here and how they connect to each other.',
  'What would break or fail if the main idea in this section were missing or wrong?',
]

const promptIndex = ref(0)
const currentPrompt = computed(() => prompts[promptIndex.value % prompts.length])

function switchPrompt() {
  promptIndex.value = (promptIndex.value + 1) % prompts.length
}

function restoreDraft() {
  if (props.mode === 'feynman_only' && props.taskId) {
    const saved = localStorage.getItem(`feynman_draft_${props.taskId}`)
    if (saved !== null && saved !== props.modelValue) {
      emit('update:modelValue', saved)
    }
  }
}

function onInput(event) {
  const value = event.target.value
  emit('update:modelValue', value)
  if (props.taskId) {
    localStorage.setItem(`feynman_draft_${props.taskId}`, value)
  }
}

onMounted(restoreDraft)
watch(() => [props.taskId, props.mode], restoreDraft)
</script>

<style scoped>
.feynman-reflection-card {
  border-radius: 16px;
  padding: 24px;
  display: grid;
  gap: 16px;
  border: none;
  background: var(--surface-container-lowest);
  box-shadow: none;
  transition: background 0.15s ease;
}

.feynman-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 2px;
}

.feynman-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted-text);
}

.feynman-hint {
  font-size: 12px;
  color: var(--muted-text);
}

.switch-prompt-btn {
  margin-left: auto;
  padding: 2px 8px;
  font-size: 12px;
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  color: var(--on-surface);
  font-family: inherit;
  font-weight: 600;
  background: var(--surface-container-low);
  cursor: pointer;
  transition: background 0.14s ease, transform 0.14s ease;
}

.switch-prompt-btn:hover:not(:disabled) {
  background: var(--surface-container-high);
}

.feynman-prompt {
  margin: 0;
  font-size: 15px;
  font-weight: 500;
  color: var(--on-surface);
  line-height: 1.5;
}

.reflection-input-shell {
  margin-top: 6px;
}

.feynman-textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 12px 14px;
  border-radius: 10px;
  border: 1px solid transparent; /* design-lint-ignore */
  background: var(--surface-container-low);
  color: var(--on-surface);
  font-family: inherit;
  font-size: 14px;
  line-height: 1.5;
  resize: vertical;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.feynman-textarea:focus {
  outline: none;
  border-color: color-mix(in srgb, var(--primary) 30%, transparent);
  background: color-mix(in srgb, var(--primary) 3%, var(--surface-container-low));
}
</style>
