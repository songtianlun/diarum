<script lang="ts">
	import { t } from '$lib/i18n';
	import { deleteMediaById, lookupMedia } from '$lib/api/media';
	import { toGalleryItem, type GalleryItem } from './galleryFeed';
	import MediaDetails from './MediaDetails.svelte';

	/** Media library details of an entry's image, found by its address. */
	let { src, onClose, onRemove }: { src: string; onClose: () => void; onRemove?: (src: string) => void } = $props();

	let item: GalleryItem | null = $state.raw(null);
	let status: 'loading' | 'ready' | 'missing' | 'error' = $state('loading');

	let confirming = $state(false);
	let removing = $state(false);
	let error = $state('');

	const used = $derived.by(() => item?.media.expand?.diary?.length ?? 0);

	// The image goes to the trash first: if that fails the entry stays as it is.
	async function remove() {
		if (removing || !onRemove) return;
		const target = src;
		const id = status === 'ready' && item?.managed ? item.media.id : undefined;
		error = '';
		if (id) {
			removing = true;
			const ok = await deleteMediaById(id);
			removing = false;
			if (!ok) {
				if (target === src) {
					confirming = false;
					error = $t('mediaLib.library.deleteFailed');
				}
				return;
			}
		}
		onRemove(target);
	}

	$effect(() => {
		const controller = new AbortController();
		status = 'loading';
		confirming = false;
		error = '';
		if (/^(data|blob):/i.test(src)) {
			status = 'missing';
			return;
		}
		lookupMedia(src, controller.signal)
			.then((media) => {
				if (controller.signal.aborted) return;
				item = media && toGalleryItem(media);
				status = media ? 'ready' : 'missing';
			})
			.catch(() => {
				if (!controller.signal.aborted) status = 'error';
			});
		return () => controller.abort();
	});
</script>

{#snippet removal(managed: boolean)}
	{#if onRemove && !confirming}
		<button class="info-btn danger" onclick={() => (confirming = true)}>{$t(managed ? 'mediaLib.details.delete' : 'mediaLib.details.remove')}</button>
	{:else if onRemove}
		<span class="text-xs text-red-300">
			{#if !managed}{$t('mediaLib.details.confirmRemove')}
			{:else if used > 1}{$t('mediaLib.details.confirmDeleteUsed', { count: used })}
			{:else}{$t('mediaLib.details.confirmDelete')}{/if}
		</span>
		<button class="info-btn danger solid" disabled={removing} onclick={remove}>
			{removing ? $t('mediaLib.library.moving') : $t(managed ? 'mediaLib.details.delete' : 'mediaLib.details.remove')}
		</button>
		<button class="info-btn" disabled={removing} onclick={() => (confirming = false)}>{$t('mediaLib.library.cancel')}</button>
	{/if}
{/snippet}

{#if status === 'ready' && item}
	<MediaDetails {item} {error} {onClose}>
		{#snippet actions()}
			{#if item && !item.managed}
				<a class="info-btn" href={item.src} target="_blank" rel="noopener noreferrer">{$t('mediaLib.library.openOriginal')}</a>
			{/if}
			{@render removal(!!item?.managed)}
		{/snippet}
	</MediaDetails>
{:else}
	<div class="info-panel flex flex-wrap items-center justify-between gap-3">
		<span class="note" role="status">{$t(`mediaLib.details.${status === 'ready' ? 'loading' : status}`)}</span>
		{#if status === 'missing'}
			<div class="flex flex-wrap items-center gap-2">{@render removal(false)}</div>
		{/if}
	</div>
{/if}

<style>
	.note {
		font-size: 13px;
		color: rgb(255 255 255 / 0.7);
	}
</style>
