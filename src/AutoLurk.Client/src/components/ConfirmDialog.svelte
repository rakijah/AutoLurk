<script lang="ts">
  let {
    title,
    text,
    action,
    onconfirm,
  }: {
    title: string;
    text: string;
    /** Label of the button that confirms. */
    action: string;
    onconfirm: () => void;
  } = $props();

  const id = $props.id();
  let dialog = $state<HTMLDialogElement>();

  export const open = () => dialog?.showModal();

  function confirm() {
    dialog?.close();
    onconfirm();
  }
</script>

<dialog bind:this={dialog} role="alertdialog" aria-labelledby="{id}-title" aria-describedby="{id}-text">
  <h2 id="{id}-title" class="wrap">{title}</h2>
  <p id="{id}-text">{text}</p>
  <div class="row">
    <!-- The first button gets the focus. -->
    <button type="button" onclick={() => dialog?.close()}>Cancel</button>
    <button type="button" class="primary" onclick={confirm}>{action}</button>
  </div>
</dialog>

<style>
  dialog {
    inline-size: min(26rem, 100vw - 2rem);
    padding: 1rem;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface);
    color: var(--text);
  }

  dialog[open] {
    display: grid;
    gap: 0.75rem;
  }

  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }

  .row {
    justify-content: end;
  }
</style>
