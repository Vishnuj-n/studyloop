<template>
  <article class="panel form-grid">
    <div class="title-with-tag">
      <h2 style="margin: 0;">Quiz Failure Rescue</h2>
      <span class="benefit-tag learning-tag">Improves Learning</span>
    </div>
    <p class="hint" style="margin-top: -10px; margin-bottom: 8px">
      Choose what happens when you fail a quiz so you can recover gaps without getting stuck.
    </p>

    <fieldset
      class="form-group fieldset-reset"
      :class="{ 'fieldset-disabled': settings.quiz_synthesis_mode === 'examiner_only' }"
      :disabled="disabled || settings.quiz_synthesis_mode === 'examiner_only'"
    >
      <legend class="sr-only">Quiz Failure Rescue Strategy</legend>
      <div class="strategy-options">
        <label
          class="strategy-option"
          :class="{ active: settings.default_remedial_strategy === 'CLASSIC' }"
        >
          <input
            v-model="settings.default_remedial_strategy"
            type="radio"
            name="default_remedial_strategy"
            value="CLASSIC"
            :disabled="disabled || settings.quiz_synthesis_mode === 'examiner_only'"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Classic Track</span>
            <span class="option-desc"
              >Reread first, then Socratic tutor if you fail again (dense text, sequential
              learning)</span
            >
          </div>
        </label>

        <label
          class="strategy-option"
          :class="{ active: settings.default_remedial_strategy === 'FAST' }"
        >
          <input
            v-model="settings.default_remedial_strategy"
            type="radio"
            name="default_remedial_strategy"
            value="FAST"
            :disabled="disabled || settings.quiz_synthesis_mode === 'examiner_only'"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Fast Track</span>
            <span class="option-desc"
              >Go directly to Socratic AI tutor (deeper encoding, conceptual topics)</span
            >
          </div>
        </label>
      </div>
      <p
        v-if="settings.quiz_synthesis_mode === 'examiner_only'"
        class="hint"
        style="margin-top: 8px;"
      >
        Not used while Examiner Only is selected — missed concepts get a 1-turn follow-up probe in the examiner.
      </p>
    </fieldset>

    <fieldset
      class="form-group fieldset-reset fieldset-divider"
    >
      <legend class="fieldset-legend">End-of-Reading Recall Check</legend>
      <p class="hint" style="margin-top: -4px; margin-bottom: 12px;">
        Choose one recall check after each reading session.
      </p>

      <div class="strategy-options">
        <label
          class="strategy-option"
          :class="{ active: settings.quiz_synthesis_mode === 'quiz_only' }"
        >
          <input
            v-model="settings.quiz_synthesis_mode"
            type="radio"
            name="quiz_synthesis_mode"
            value="quiz_only"
            :disabled="disabled"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Quiz Only (MCQ)</span>
            <span class="option-desc">
              Standard multiple-choice quiz after reading. Fast, objective check of key facts and concepts.
            </span>
          </div>
        </label>

        <label
          class="strategy-option"
          :class="{ active: settings.quiz_synthesis_mode === 'examiner_only' }"
        >
          <input
            v-model="settings.quiz_synthesis_mode"
            type="radio"
            name="quiz_synthesis_mode"
            value="examiner_only"
            :disabled="disabled"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Examiner Only (No Quiz)</span>
            <span class="option-desc">
              Skips MCQs and opens the spoken/written Examiner directly after reading, with a 1-turn follow-up probe if you miss anything.
            </span>
          </div>
        </label>
      </div>
    </fieldset>
  </article>
</template>

<script setup>
defineProps({
  settings: { type: Object, required: true },
  disabled: { type: Boolean, default: false },
})
</script>

<style scoped>
label {
  font-weight: 600;
  font-size: 14px;
  color: var(--on-surface);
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

.strategy-options {
  display: flex;
  gap: 16px;
  margin-top: 8px;
}

.strategy-option {
  flex: 1;
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 16px;
  border-radius: 12px;
  cursor: pointer;
  transition: all 0.2s ease;
  background: var(--surface-container-low);
  border: none;
  color: var(--on-surface);
}

.fieldset-reset {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}

.fieldset-disabled {
  opacity: 0.55;
}

.fieldset-disabled .strategy-option {
  cursor: not-allowed;
}

.fieldset-disabled .strategy-option:hover {
  background: var(--surface-container-low);
  box-shadow: none;
}

.fieldset-disabled input[type='radio'] {
  cursor: not-allowed !important;
}

.fieldset-divider {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.fieldset-legend {
  display: block;
  margin-bottom: 8px;
  font-weight: 600;
  font-size: 14px;
  color: var(--on-surface);
  padding: 0;
}

.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

.strategy-option:hover {
  background: var(--surface-container-lowest);
  box-shadow: 0 8px 16px color-mix(in srgb, var(--on-surface) 6%, transparent);
}

.strategy-option:focus-within {
  outline: 2px solid var(--primary);
  outline-offset: 2px;
}

.strategy-option.active {
  background: var(--surface-container-lowest);
  box-shadow: 0 0 0 2px var(--primary);
}

.strategy-option input[type='radio'] {
  margin-top: 4px;
  accent-color: var(--primary);
  cursor: pointer;
}

.strategy-option input[type='radio']:focus-visible {
  outline: 2px solid var(--primary);
  outline-offset: 2px;
}

.option-title {
  display: block;
  font-size: 1rem;
  font-weight: 600;
  color: var(--on-surface);
}

input[type='number'] {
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
  width: 100%;
  box-sizing: border-box;
}

input[type='number']:focus {
  border-color: var(--primary);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--primary) 15%, transparent);
  outline: none;
}

.option-desc {
  display: block;
  font-size: 0.85rem;
  color: var(--muted-text);
  margin-top: 4px;
  line-height: 1.4;
}
</style>
