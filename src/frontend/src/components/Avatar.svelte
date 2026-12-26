<script lang="ts">
  let { url, size = 28 }: { url: string | null | undefined; size?: number } = $props();
</script>

<!-- Empty: the channel is unknown or its picture isn't known yet. -->
<span class="avatar" style:--size="{size}px">
  {#if url}<img src={url} alt="" width={size} height={size} loading="lazy" referrerpolicy="no-referrer" />{/if}
</span>

<style>
  .avatar {
    display: inline-block;
    flex: none;
    inline-size: var(--size);
    block-size: var(--size);
    border-radius: 50%;
    overflow: hidden;
    vertical-align: middle;
  }

  .avatar:empty {
    border: 1px dashed var(--border);
  }

  img {
    display: block;
    inline-size: 100%;
    block-size: 100%;
  }
</style>
