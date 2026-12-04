<template>
  <article class="panel form-grid">
    <div class="title-with-tag">
      <h2 style="margin: 0;">Quiz Failure Rescue</h2>
      <span class="benefit-tag learning-tag">Improves Learning</span>
    </div>
    <p class="hint" style="margin-top: -10px; margin-bottom: 8px">
      Choose what happens when you fail a quiz so you can recover gaps without getting stuck.
    </p>

    <div class="form-group">
      <div class="strategy-options">
        <label
          class="strategy-option"
          :class="{ active: settings.default_remedial_strategy === 'CLASSIC' }"
        >
          <input
            v-model="settings.default_remedial_strategy"
            type="radio"
            value="CLASSIC"
            :disabled="disabled"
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
            value="FAST"
            :disabled="disabled"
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
    </div>

    <div class="form-group" style="margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));">
      <label style="display: block; margin-bottom: 8px;">End-of-Reading Recall Check</label>
      <p class="hint" style="margin-top: -4px; margin-bottom: 12px;">
        Choose if and how you summarize what you learned in your own words after reading.
      </p>

      <div class="strategy-options">
        <label
          class="strategy-option"
          :class="{ active: settings.quiz_synthesis_mode === 'feynman' }"
        >
          <input
            v-model="settings.quiz_synthesis_mode"
            type="radio"
            value="feynman"
            :disabled="disabled"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">In-Quiz Reflection (Feynman)</span>
            <span class="option-desc">
              Optional 2&ndash;4 sentence summary at the bottom of the quiz with instant AI feedback.
            </span>
          </div>
        </label>

        <label
          class="strategy-option"
          :class="{ active: settings.quiz_synthesis_mode === 'feynman_only' }"
        >
          <input
            v-model="settings.quiz_synthesis_mode"
            type="radio"
            value="feynman_only"
            :disabled="disabled"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Instant Recall Only (No Quiz)</span>
            <span class="option-desc">
              Skips multiple-choice questions for a quick voice/text explanation check right after reading.
            </span>
          </div>
        </label>

        <label
          class="strategy-option"
          :class="{ active: settings.quiz_synthesis_mode === 'viva' }"
        >
          <input
            v-model="settings.quiz_synthesis_mode"
            type="radio"
            value="viva"
            :disabled="disabled"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Viva Bonus Challenge</span>
            <span class="option-desc">
              Standard quiz first; after passing, unlocks an oral/written Viva challenge for bonus XP &amp; loot.
            </span>
          </div>
        </label>

        <label
          class="strategy-option"
          :class="{ active: settings.quiz_synthesis_mode === 'off' }"
        >
          <input
            v-model="settings.quiz_synthesis_mode"
            type="radio"
            value="off"
            :disabled="disabled"
            style="cursor: pointer"
          />
          <div class="option-content">
            <span class="option-title">Off (Quiz Only)</span>
            <span class="option-desc">
              Standard multiple-choice quiz only, with no extra reflection prompt or Viva challenge.
            </span>
          </div>
        </label>
      </div>
    </div>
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

.strategy-option:hover {
  background: var(--surface-container-lowest);
  box-shadow: 0 8px 16px color-mix(in srgb, var(--on-surface) 6%, transparent);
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
