<script lang="ts">
  let { label, size = 16 }: { label: string; size?: number } = $props();
</script>

<!-- Indeterminate: no value. -->
<progress class="spinner" aria-label={label} style:--size="{size}px"></progress>

<style>
  @property --arc-start {
    syntax: '<angle>';
    inherits: false;
    initial-value: 0deg;
  }

  @property --arc-end {
    syntax: '<angle>';
    inherits: false;
    initial-value: 0deg;
  }

  .spinner::-webkit-progress-bar,
  .spinner::-webkit-progress-value {
    display: none;
    background: none;
  }

  .spinner::-moz-progress-bar {
    display: none;
    background: none;
  }

  .spinner {
    --thickness: 2px;
    --from: calc(90deg + var(--arc-start, 0deg));
    --to: calc(90deg + var(--arc-end, 158deg));
    flex: none;
    inline-size: var(--size);
    block-size: var(--size);
    border-radius: 50%;
    appearance: none;
    background: conic-gradient(from var(--from), currentColor calc(var(--to) - var(--from)), transparent 0)
      color-mix(in srgb, currentColor 20%, transparent);
    animation:
      spin 1.5s linear infinite,
      dash 3s ease-in-out infinite;

    @supports (background-clip: border-area) {
      background-clip: border-area;
      border: var(--thickness) solid transparent;
      background-origin: border-box;
    }

    @supports not (background-clip: border-area) {
      --clip: calc(100% - var(--thickness));
      mask-image: radial-gradient(farthest-side, transparent var(--clip), black var(--clip));
      border: 0;
    }

    @media (forced-colors: active) {
      forced-color-adjust: none;
      color: CanvasText;
    }

    /* A slow turn only, so it still shows that something is going on. */
    @media (prefers-reduced-motion: reduce) {
      --arc-end: 158deg;
      animation: spin 6s linear infinite;
    }
  }

  @keyframes spin {
    to {
      rotate: 1turn;
    }
  }

  @keyframes dash {
    from {
      --arc-start: 0deg;
      --arc-end: 3deg;
    }
    50% {
      --arc-start: 100deg;
      --arc-end: 358deg;
    }
    to {
      --arc-start: 360deg;
      --arc-end: 363deg;
    }
  }
</style>
