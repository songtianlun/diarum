<script lang="ts">
	import type { Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { t, getIntlLocale } from '$lib/i18n';
	import { formatCoordinates, formatTaken } from '$lib/components/map/photos';
	import { formatDayLabel, storageLabel, type GalleryItem } from './galleryFeed';

	/** An image's details, shown under it in the lightbox. */
	let { item, error = '', onClose, actions }: { item: GalleryItem; error?: string; onClose: () => void; actions?: Snippet } = $props();

	function formatTimestamp(value: string | undefined): string {
		if (!value) return '';
		const date = new Date(value.replace(' ', 'T'));
		if (Number.isNaN(date.getTime())) return value;
		return date.toLocaleString(getIntlLocale(), { year: 'numeric', month: 'long', day: 'numeric', hour: '2-digit', minute: '2-digit' });
	}

	function goToDiary(date: string) {
		onClose();
		goto(`/diary/${date}`);
	}
</script>

<div class="info-panel">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<div class="font-medium truncate">{item.title}</div>
			<div class="text-xs text-white/60 mt-0.5">
				{#if item.managed}
					{#if item.media.date}{formatDayLabel(item.date)}{' · '}{/if}{$t('mediaLib.library.uploaded', { time: formatTimestamp(item.media.created) })}{#if $storageLabel(item)}{' · '}{$storageLabel(item)}{/if}
				{:else}
					{#if item.date}{formatDayLabel(item.date)}{' · '}{/if}{$t('mediaLib.library.external')}
				{/if}
			</div>
		</div>

		<div class="flex flex-wrap items-center gap-2">
			{@render actions?.()}
		</div>
	</div>

	{#if item.media.expand?.diary && item.media.expand.diary.length > 0}
		<div class="flex flex-wrap items-center gap-2 mt-3">
			<span class="text-xs text-white/60">{$t('mediaLib.library.linkedDiaries')}</span>
			{#each item.media.expand.diary as diary}
				<button class="info-chip" onclick={() => goToDiary(diary.date.split(' ')[0])}>
					{diary.date?.split(' ')[0]}
				</button>
			{/each}
		</div>
	{/if}

	{#if item.media.location}
		{@const location = item.media.location}
		<div class="flex flex-wrap items-center gap-x-3 gap-y-2 mt-3 text-xs text-white/60">
			<a class="info-chip location" href="/map?photo={encodeURIComponent(item.media.id ?? '')}&at={location.lat},{location.lng}" title={$t('photoMap.showOnMap')}>
				<svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z" /><circle cx="12" cy="10" r="2.5" stroke-width="2" /></svg>
				<span class="tabular-nums">{formatCoordinates(location.lat, location.lng)}</span>
				<span class="text-white/60">{$t('photoMap.showOnMap')} →</span>
			</a>
			{#if location.taken}<span>{$t('photoMap.takenAt', { time: formatTaken(location.taken) })}</span>{/if}
		</div>
	{/if}

	{#if !item.managed}
		<div class="text-xs text-white/60 mt-2">{$t('mediaLib.library.externalHint')}</div>
	{/if}

	{#if error}
		<div class="text-xs text-red-300 mt-2">{error}</div>
	{/if}
</div>

<style>
	.info-chip {
		padding: 3px 10px;
		border-radius: 999px;
		border: 0;
		background: rgb(255 255 255 / 0.12);
		color: #fff;
		font-size: 12px;
		cursor: pointer;
		transition: background 0.15s ease;
	}

	.info-chip.location {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: 30px;
	}

	.info-chip:hover {
		background: rgb(255 255 255 / 0.22);
	}
</style>
