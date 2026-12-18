<script lang="ts" generics="T extends string">
	/**
	 * Storage picker: one of the system S3 services an administrator offers
	 * for this use, or a custom connection. The custom fields (children) stay
	 * folded away until "Custom" is chosen.
	 */
	import { untrack, type Snippet } from 'svelte';
	import type { SystemS3Option } from '$lib/api/admin';
	import { t } from '$lib/i18n';

	let {
		source = $bindable(),
		systemId = $bindable(''),
		options,
		missingText,
		legacy,
		id,
		disabled = false,
		children
	}: {
		source: T;
		/** The chosen system S3 service while source is "system". */
		systemId?: string;
		/** System S3 services offered for this use, with where it writes on each. */
		options: SystemS3Option[];
		/** Shown when the chosen system service is not (or no longer) offered. */
		missingText: string;
		/** An older source still selected by saved settings, offered only while selected. */
		legacy?: { value: string; label: string; hint: string };
		id?: string;
		disabled?: boolean;
		children?: Snippet;
	} = $props();

	// Offer the legacy option only when the saved settings use it, and keep it
	// while this form is open so switching away can be undone.
	const initial = untrack(() => source);
	let legacyOption = $derived(legacy && initial === legacy.value ? legacy : undefined);

	let value = $derived(source === 'system' ? `system:${systemId ?? ''}` : (source as string));
	let chosen = $derived(source === 'system' ? options.find((o) => o.id === systemId) : undefined);
	// A saved choice that is no longer offered stays visible, marked.
	let missing = $derived(source === 'system' && !chosen);

	function choose(next: string) {
		if (next.startsWith('system:')) {
			systemId = next.slice('system:'.length);
			source = 'system' as T;
		} else {
			source = next as T;
		}
	}
</script>

<div class="space-y-2">
	<label for={id} class="block text-xs text-muted-foreground">{$t('s3.storage')}</label>
	<select
		{id}
		{value}
		onchange={(e) => choose(e.currentTarget.value)}
		{disabled}
		class="w-full sm:w-80 px-3 py-2 bg-background border border-border rounded-lg text-sm focus:outline-none focus:ring-2 focus:ring-primary/40 disabled:opacity-60"
	>
		{#if options.length}
			<optgroup label={$t('s3.systemGroup')}>
				{#each options as option (option.id)}
					<option value="system:{option.id}">{option.name}</option>
				{/each}
			</optgroup>
		{/if}
		{#if missing}
			<option value={value}>{$t('s3.systemNotReady')}</option>
		{/if}
		{#if legacyOption}<option value={legacyOption.value}>{legacyOption.label}</option>{/if}
		<option value="custom">{$t('s3.custom')}</option>
	</select>

	{#if source === 'system'}
		{#if chosen}
			<p class="text-xs text-muted-foreground break-all">{$t('s3.systemPath', { name: chosen.name, path: chosen.path })}</p>
		{:else}
			<p class="text-xs text-amber-600 dark:text-amber-400">{missingText}</p>
		{/if}
	{:else if legacyOption && source === legacyOption.value}
		<p class="text-xs text-muted-foreground break-all">{legacyOption.hint}</p>
	{:else if source === 'custom'}
		{#if !options.length}
			<p class="text-xs text-muted-foreground">{$t('s3.noSystemOffered')}</p>
		{/if}
		{#if children}<div class="pt-1 animate-fade-in">{@render children()}</div>{/if}
	{/if}
</div>
