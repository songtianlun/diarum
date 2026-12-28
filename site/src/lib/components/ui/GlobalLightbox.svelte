<script lang="ts">
	import Lightbox from './Lightbox.svelte';
	import EntryMediaDetails from '$lib/components/media/EntryMediaDetails.svelte';
	import { lightbox, closeLightbox, removeFromEntry } from '$lib/stores/lightbox';
</script>

{#if $lightbox}
	<Lightbox items={$lightbox.items} bind:index={$lightbox.index} onClose={closeLightbox} hasInfo={!!$lightbox.details}>
		<svelte:fragment slot="info" let:item>
			<EntryMediaDetails src={item.ref ?? item.src} onClose={closeLightbox} onRemove={$lightbox?.onRemove ? removeFromEntry : undefined} />
		</svelte:fragment>
	</Lightbox>
{/if}
