<script lang="ts">
	/**
	 * Admin → S3 storage: the system S3 services of this server. Each one is
	 * an S3 connection with a global prefix, offered for some uses: user
	 * images, user backups and the log archives (audit log and visitor
	 * statistics). Wherever storage is chosen, the services offered for that
	 * use appear next to "Custom S3".
	 */
	import { onMount } from 'svelte';
	import {
		createSystemS3,
		deleteSystemS3,
		listSystemS3,
		testSavedSystemS3,
		testSystemS3,
		updateSystemS3,
		type SystemS3Input,
		type SystemS3Service,
		type SystemS3Uses
	} from '$lib/api/admin';
	import S3Fields from '$lib/components/storage/S3Fields.svelte';
	import { t } from '$lib/i18n';

	const DEFAULT_PREFIX = 'diarum';
	type Use = keyof SystemS3Uses;
	const USES: Use[] = ['images', 'backups', 'logs'];

	let services = $state<SystemS3Service[]>([]);
	let maxServices = $state(50);
	let loading = $state(true);
	let error = $state('');
	let message = $state<{ ok: boolean; text: string } | null>(null);

	// The editor: a new service (id '') or a saved one.
	let editing = $state<{ id: string; form: SystemS3Input; saved: string } | null>(null);
	let saving = $state(false);
	let testingForm = $state(false);
	let formResult = $state<{ ok: boolean; text: string } | null>(null);

	// Per-card actions.
	let testingId = $state('');
	let cardResult = $state<Record<string, { ok: boolean; text: string }>>({});
	let confirmDelete = $state('');
	let deletingId = $state('');

	onMount(() => {
		void load();
	});

	async function load() {
		loading = true;
		error = '';
		try {
			const res = await listSystemS3();
			services = res.services;
			maxServices = res.max_services;
		} catch (e) {
			error = e instanceof Error ? e.message : $t('admin.loadFailed');
		}
		loading = false;
	}

	function flash(ok: boolean, text: string) {
		message = { ok, text };
		setTimeout(() => {
			if (message?.text === text) message = null;
		}, ok ? 4000 : 10000);
	}

	function blank(): SystemS3Input {
		return {
			name: services.length ? '' : $t('s3.admin.defaultName'),
			s3: { bucket: '', region: '', endpoint: '', access_key: '', secret: '', force_path_style: false, prefix: DEFAULT_PREFIX },
			public_url: '',
			uses: { images: true, backups: true, logs: true }
		};
	}

	function openNew() {
		const form = blank();
		editing = { id: '', form, saved: JSON.stringify(form) };
		formResult = null;
		confirmDelete = '';
	}

	function openEdit(service: SystemS3Service) {
		const form: SystemS3Input = {
			name: service.name,
			s3: { ...service.s3, secret: '' },
			public_url: service.public_url ?? '',
			uses: { ...service.uses }
		};
		editing = { id: service.id, form, saved: JSON.stringify(form) };
		formResult = null;
		confirmDelete = '';
	}

	function closeEditor() {
		editing = null;
		formResult = null;
	}

	async function save() {
		if (!editing) return;
		saving = true;
		formResult = null;
		try {
			const result = editing.id ? await updateSystemS3(editing.id, editing.form) : await createSystemS3(editing.form);
			const index = services.findIndex((s) => s.id === result.id);
			services = index >= 0 ? services.map((s, i) => (i === index ? result : s)) : [...services, result];
			flash(true, editing.id ? $t('s3.admin.saved') : $t('s3.admin.created', { name: result.name }));
			editing = null;
		} catch (e) {
			formResult = { ok: false, text: e instanceof Error ? e.message : $t('s3.admin.saveFailed') };
		}
		saving = false;
	}

	async function testForm() {
		if (!editing) return;
		testingForm = true;
		formResult = null;
		try {
			await testSystemS3(editing.form, editing.id);
			formResult = { ok: true, text: $t('s3.admin.testOk') };
		} catch (e) {
			formResult = { ok: false, text: e instanceof Error ? e.message : $t('s3.admin.testFailed') };
		}
		testingForm = false;
	}

	async function testCard(service: SystemS3Service) {
		testingId = service.id;
		const { [service.id]: _, ...rest } = cardResult;
		cardResult = rest;
		try {
			await testSavedSystemS3(service.id);
			cardResult = { ...cardResult, [service.id]: { ok: true, text: $t('s3.admin.testOk') } };
		} catch (e) {
			cardResult = { ...cardResult, [service.id]: { ok: false, text: e instanceof Error ? e.message : $t('s3.admin.testFailed') } };
		}
		testingId = '';
	}

	async function remove(service: SystemS3Service) {
		deletingId = service.id;
		try {
			await deleteSystemS3(service.id);
			services = services.filter((s) => s.id !== service.id);
			flash(true, $t('s3.admin.deleted', { name: service.name }));
		} catch (e) {
			flash(false, e instanceof Error ? e.message : $t('s3.admin.deleteFailed'));
		}
		deletingId = '';
		confirmDelete = '';
	}

	function clean(prefix: string): string {
		return prefix
			.split(/[\\/]+/)
			.map((part) => part.trim())
			.filter((part) => part && part !== '.' && part !== '..')
			.join('/');
	}

	function host(endpoint: string): string {
		if (!endpoint) return 'AWS S3';
		try {
			return new URL(endpoint.includes('://') ? endpoint : `https://${endpoint}`).host;
		} catch {
			return endpoint;
		}
	}

	/** What relies on a service, as short phrases. */
	function usageList(service: SystemS3Service): string[] {
		const u = service.usage;
		const out: string[] = [];
		if (u.audit) out.push($t('s3.admin.usageAudit'));
		if (u.visits) out.push($t('s3.admin.usageVisits'));
		if (u.backup_users) out.push($t('s3.admin.usageBackups', { count: u.backup_users }));
		if (u.image_users) out.push($t('s3.admin.usageImages', { count: u.image_users }));
		if (u.image_files) out.push($t('s3.admin.usageImageFiles', { count: u.image_files }));
		return out;
	}

	function inUse(service: SystemS3Service): boolean {
		const u = service.usage;
		return u.audit || u.visits || u.backup_users > 0 || u.image_users > 0 || u.image_files > 0;
	}

	/** Whether a use cannot be switched off now, and why. */
	function lockReason(use: Use): string {
		const service = editing?.id ? services.find((s) => s.id === editing!.id) : undefined;
		if (!service || !service.uses[use]) return '';
		const u = service.usage;
		if (use === 'logs' && (u.audit || u.visits)) return $t('s3.admin.lockLogs');
		if (use === 'backups' && u.backup_users) return $t('s3.admin.lockBackups', { count: u.backup_users });
		if (use === 'images' && u.image_users) return $t('s3.admin.lockImages', { count: u.image_users });
		return '';
	}

	const useStyle: Record<Use, string> = {
		images: 'bg-sky-500/10 text-sky-700 dark:text-sky-300 ring-sky-500/25',
		backups: 'bg-violet-500/10 text-violet-700 dark:text-violet-300 ring-violet-500/25',
		logs: 'bg-amber-500/10 text-amber-700 dark:text-amber-300 ring-amber-500/25'
	};

	let editedService = $derived(editing?.id ? services.find((s) => s.id === editing!.id) : undefined);
	let dirty = $derived(!!editing && JSON.stringify(editing.form) !== editing.saved);
	let complete = $derived(
		!!editing && !!(editing.form.s3.bucket.trim() && editing.form.s3.region.trim() && editing.form.s3.access_key.trim() && (editing.form.s3.secret || editedService?.secret_set))
	);
	let canSave = $derived(!!editing && complete && !!editing.form.name.trim() && (dirty || !editing.id));
	let root = $derived(editing ? clean(editing.form.s3.prefix) || DEFAULT_PREFIX : DEFAULT_PREFIX);
	let layout = $derived(
		editing
			? [
					{ use: 'images' as Use, label: $t('s3.admin.useImages'), path: `${root}/images/<user-id>/media/<id>/<file>` },
					{ use: 'backups' as Use, label: $t('s3.admin.useBackups'), path: `${root}/user-backups/<user-id>/<backup>.zip` },
					{ use: 'logs' as Use, label: $t('s3.admin.layoutAudit'), path: `${root}/audit/YYYY-MM-DD.log.gz` },
					{ use: 'logs' as Use, label: $t('s3.admin.layoutVisits'), path: `${root}/visits/YYYY/YYYY-MM-DD.jsonl.gz` }
				].filter((row) => editing!.form.uses[row.use])
			: []
	);
	// Moving the bucket or prefix leaves what is already written behind.
	let relocating = $derived(
		!!editing && !!editedService && inUse(editedService) && (editing.form.s3.bucket.trim() !== editedService.s3.bucket || root !== editedService.s3.prefix)
	);
	const input = 'mt-1 w-full px-3 py-2 bg-background border border-border rounded-lg text-sm focus:outline-none focus:ring-2 focus:ring-primary/40';
</script>

{#snippet useIcon(use: Use, cls: string)}
	{#if use === 'images'}
		<svg class={cls} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" /></svg>
	{:else if use === 'backups'}
		<svg class={cls} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 8h14M5 8a2 2 0 110-4h14a2 2 0 110 4M5 8v10a2 2 0 002 2h10a2 2 0 002-2V8m-9 4h4" /></svg>
	{:else}
		<svg class={cls} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" /></svg>
	{/if}
{/snippet}

<div class="space-y-4">
	{#if message}
		<div class="sticky top-12 z-10 p-3 rounded-lg text-sm shadow-sm animate-fade-in break-words {message.ok ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border border-emerald-500/20' : 'bg-destructive/10 text-destructive border border-destructive/20'}">{message.text}</div>
	{/if}

	<section class="bg-card rounded-xl shadow-sm border border-border/50 p-4 sm:p-6 animate-fade-in">
		<div class="flex flex-col sm:flex-row sm:items-start justify-between gap-3">
			<div class="min-w-0">
				<h2 class="text-lg font-semibold text-foreground flex flex-wrap items-center gap-2">
					{$t('s3.admin.heading')}
					{#if !loading && !error}
						<span class="px-2 py-0.5 rounded-full text-[11px] font-medium ring-1 ring-inset bg-muted text-muted-foreground ring-border">{$t('s3.admin.count', { count: services.length })}</span>
					{/if}
				</h2>
				<p class="text-sm text-muted-foreground mt-1">{$t('s3.admin.description')}</p>
			</div>
			<div class="flex items-center gap-2 flex-shrink-0">
				<button onclick={load} disabled={loading} title={$t('admin.refresh')} aria-label={$t('admin.refresh')} class="p-2 rounded-lg text-muted-foreground hover:text-foreground hover:bg-muted/60 transition-colors disabled:opacity-50">
					<svg class="w-4 h-4 {loading ? 'animate-spin' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" /></svg>
				</button>
				{#if services.length && !editing}
					<button onclick={openNew} disabled={services.length >= maxServices} class="inline-flex items-center gap-1.5 px-3.5 py-2 bg-primary text-primary-foreground rounded-lg text-sm hover:bg-primary/90 disabled:opacity-50">
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" /></svg>
						{$t('s3.admin.add')}
					</button>
				{/if}
			</div>
		</div>
		<div class="mt-4 grid gap-2 sm:grid-cols-3">
			{#each USES as use}
				<div class="flex items-start gap-2.5 rounded-lg bg-muted/40 p-2.5">
					<span class="mt-0.5 inline-flex p-1.5 rounded-md ring-1 ring-inset {useStyle[use]}">{@render useIcon(use, 'w-3.5 h-3.5')}</span>
					<span class="min-w-0">
						<span class="block text-xs font-medium text-foreground">{$t(`s3.admin.use${use[0].toUpperCase()}${use.slice(1)}`)}</span>
						<span class="block text-[11px] text-muted-foreground leading-snug">{$t(`s3.admin.use${use[0].toUpperCase()}${use.slice(1)}Desc`)}</span>
					</span>
				</div>
			{/each}
		</div>
	</section>

	{#if editing}
		<section class="bg-card rounded-xl shadow-sm border-2 border-primary/30 p-4 sm:p-6 animate-fade-in" aria-label={editing.id ? $t('s3.admin.editTitle') : $t('s3.admin.addTitle')}>
			<div class="flex items-center justify-between gap-3 mb-4">
				<h3 class="font-semibold text-foreground">{editing.id ? $t('s3.admin.editTitle') : $t('s3.admin.addTitle')}</h3>
				<button onclick={closeEditor} class="p-1.5 rounded-lg text-muted-foreground hover:text-foreground hover:bg-muted/60" aria-label={$t('common.cancel')}>
					<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" /></svg>
				</button>
			</div>

			<label class="block text-sm max-w-md">
				<span class="text-muted-foreground text-xs">{$t('s3.admin.name')}</span>
				<input bind:value={editing.form.name} maxlength="60" autocomplete="off" placeholder={$t('s3.admin.namePlaceholder')} class={input} />
				<span class="mt-1 block text-[11px] text-muted-foreground">{$t('s3.admin.nameHint')}</span>
			</label>

			<div class="mt-5 pt-4 border-t border-border/50">
				<div class="text-sm font-medium text-foreground mb-3">{$t('s3.admin.connection')}</div>
				<S3Fields bind:s3={editing.form.s3} secretSet={editedService?.secret_set ?? false} prefixLabel={$t('s3.admin.globalPrefix')} prefixPlaceholder={DEFAULT_PREFIX} prefixHint={$t('s3.admin.globalPrefixHint')} />
			</div>

			<div class="mt-5 pt-4 border-t border-border/50">
				<div class="text-sm font-medium text-foreground">{$t('s3.admin.uses')}</div>
				<p class="text-xs text-muted-foreground mt-0.5 mb-3">{$t('s3.admin.usesHint')}</p>
				<div class="grid gap-2 sm:grid-cols-3">
					{#each USES as use}
						{@const lock = lockReason(use)}
						<label class="relative flex items-start gap-3 rounded-xl border p-3 transition-colors {lock ? 'cursor-not-allowed' : 'cursor-pointer'} {editing.form.uses[use] ? 'border-primary/60 bg-primary/5' : 'border-border/60 hover:border-border'}">
							<input type="checkbox" bind:checked={editing.form.uses[use]} disabled={!!lock} class="mt-0.5 h-4 w-4 rounded border-border accent-[hsl(var(--primary))]" />
							<span class="min-w-0">
								<span class="flex items-center gap-1.5 text-sm font-medium text-foreground">{@render useIcon(use, 'w-4 h-4 text-muted-foreground')}{$t(`s3.admin.use${use[0].toUpperCase()}${use.slice(1)}`)}</span>
								<span class="block text-[11px] text-muted-foreground mt-0.5 leading-snug">{$t(`s3.admin.use${use[0].toUpperCase()}${use.slice(1)}Desc`)}</span>
								{#if lock}<span class="block text-[11px] text-amber-600 dark:text-amber-400 mt-1">{lock}</span>{/if}
							</span>
						</label>
					{/each}
				</div>
				{#if editing.form.uses.images}
					<label class="block text-sm mt-4 animate-fade-in">
						<span class="text-muted-foreground text-xs">{$t('s3.admin.publicUrl')}</span>
						<input type="url" inputmode="url" bind:value={editing.form.public_url} autocomplete="off" spellcheck="false" placeholder="https://cdn.example.com" class="{input} font-mono" />
						<span class="mt-1 block text-[11px] text-muted-foreground">{$t('s3.admin.publicUrlHint')}</span>
					</label>
				{/if}
			</div>

			{#if layout.length}
				<div class="mt-5 rounded-lg bg-muted/40 p-3">
					<div class="text-xs font-medium text-foreground mb-2">{$t('s3.admin.layout')}</div>
					<dl class="grid gap-1.5 text-xs">
						{#each layout as row}
							<div class="flex flex-col sm:flex-row sm:gap-3">
								<dt class="text-muted-foreground sm:w-40 shrink-0">{row.label}</dt>
								<dd class="font-mono text-foreground break-all">{row.path}</dd>
							</div>
						{/each}
					</dl>
				</div>
			{/if}

			{#if relocating}
				<p class="mt-4 p-2.5 rounded-lg bg-amber-500/10 text-amber-700 dark:text-amber-300 text-xs">{$t('s3.admin.changeWarning')}</p>
			{/if}
			{#if formResult}
				<p class="mt-4 p-2.5 rounded-lg text-xs break-words {formResult.ok ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' : 'bg-destructive/10 text-destructive'}">{formResult.text}</p>
			{/if}

			<div class="mt-5 flex flex-wrap items-center gap-2">
				<button onclick={save} disabled={saving || !canSave} class="px-4 py-2 bg-primary text-primary-foreground rounded-lg text-sm hover:bg-primary/90 disabled:opacity-50 disabled:cursor-not-allowed">{saving ? $t('s3.admin.checking') : editing.id ? $t('common.save') : $t('s3.admin.create')}</button>
				<button onclick={testForm} disabled={testingForm || !complete} class="px-4 py-2 rounded-lg border border-border/60 text-sm hover:bg-muted/50 disabled:opacity-50 disabled:cursor-not-allowed">{testingForm ? $t('s3.admin.testing') : $t('s3.admin.test')}</button>
				<button onclick={closeEditor} class="px-4 py-2 rounded-lg text-sm text-muted-foreground hover:text-foreground hover:bg-muted/50">{$t('common.cancel')}</button>
				<span class="text-[11px] text-muted-foreground">{$t('s3.admin.saveChecks')}</span>
			</div>
		</section>
	{/if}

	{#if error}
		<div class="p-3 bg-destructive/10 text-destructive rounded-lg text-sm flex items-center justify-between gap-3"><span>{error}</span><button onclick={load} class="underline">{$t('admin.retry')}</button></div>
	{:else if loading && !services.length}
		<div class="space-y-3">{#each Array(2) as _}<div class="h-28 rounded-xl bg-muted/40 animate-pulse"></div>{/each}</div>
	{:else if !services.length && !editing}
		<section class="bg-card rounded-xl shadow-sm border border-dashed border-border p-8 text-center animate-fade-in">
			<div class="mx-auto w-12 h-12 rounded-full bg-primary/10 text-primary flex items-center justify-center">
				<svg class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 7v10c0 2.21 3.582 4 8 4s8-1.79 8-4V7M4 7c0 2.21 3.582 4 8 4s8-1.79 8-4M4 7c0-2.21 3.582-4 8-4s8 1.79 8 4" /></svg>
			</div>
			<h3 class="mt-3 font-semibold text-foreground">{$t('s3.admin.emptyTitle')}</h3>
			<p class="mt-1 text-sm text-muted-foreground max-w-md mx-auto">{$t('s3.admin.emptyDesc')}</p>
			<button onclick={openNew} class="mt-4 inline-flex items-center gap-1.5 px-4 py-2 bg-primary text-primary-foreground rounded-lg text-sm hover:bg-primary/90">
				<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" /></svg>
				{$t('s3.admin.addFirst')}
			</button>
		</section>
	{:else}
		<div class="grid gap-3">
			{#each services as service (service.id)}
				{@const usage = usageList(service)}
				{@const used = inUse(service)}
				<article class="bg-card rounded-xl shadow-sm border border-border/50 p-4 sm:p-5 {editing?.id === service.id ? 'opacity-60' : ''}">
					<div class="flex flex-col sm:flex-row sm:items-start justify-between gap-3">
						<div class="min-w-0">
							<div class="flex flex-wrap items-center gap-2">
								<h3 class="font-semibold text-foreground truncate">{service.name}</h3>
								<span class="px-2 py-0.5 rounded-full text-[11px] font-medium ring-1 ring-inset {service.configured ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 ring-emerald-500/20' : 'bg-muted text-muted-foreground ring-border'}">{service.configured ? $t('s3.admin.statusReady') : $t('s3.admin.statusMissing')}</span>
							</div>
							<div class="mt-1.5 text-xs text-muted-foreground font-mono break-all">s3://{service.s3.bucket}/{service.s3.prefix}/ <span class="font-sans">· {host(service.s3.endpoint)} · {service.s3.region}</span></div>
						</div>
						<div class="flex items-center gap-1.5 flex-shrink-0">
							<button onclick={() => testCard(service)} disabled={testingId === service.id} class="px-3 py-1.5 rounded-lg border border-border/60 text-xs hover:bg-muted/50 disabled:opacity-50">{testingId === service.id ? $t('s3.admin.testing') : $t('s3.admin.testShort')}</button>
							<button onclick={() => openEdit(service)} disabled={!!editing} class="px-3 py-1.5 rounded-lg border border-border/60 text-xs hover:bg-muted/50 disabled:opacity-50">{$t('s3.admin.edit')}</button>
							{#if confirmDelete === service.id}
								<button onclick={() => remove(service)} disabled={deletingId === service.id} class="px-3 py-1.5 rounded-lg bg-destructive text-destructive-foreground text-xs hover:bg-destructive/90 disabled:opacity-50">{$t('s3.admin.confirmDelete')}</button>
								<button onclick={() => (confirmDelete = '')} class="px-2 py-1.5 rounded-lg text-xs text-muted-foreground hover:text-foreground">{$t('common.cancel')}</button>
							{:else}
								<button onclick={() => (confirmDelete = service.id)} disabled={used} title={used ? $t('s3.admin.deleteBlocked') : ''} class="px-3 py-1.5 rounded-lg text-xs text-destructive hover:bg-destructive/10 disabled:opacity-40 disabled:cursor-not-allowed">{$t('s3.admin.delete')}</button>
							{/if}
						</div>
					</div>

					<div class="mt-3 flex flex-wrap items-center gap-1.5">
						{#each USES as use}
							{#if service.uses[use]}
								<span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-medium ring-1 ring-inset {useStyle[use]}">{@render useIcon(use, 'w-3 h-3')}{$t(`s3.admin.use${use[0].toUpperCase()}${use.slice(1)}`)}</span>
							{/if}
						{/each}
						{#if !service.uses.images && !service.uses.backups && !service.uses.logs}
							<span class="px-2 py-0.5 rounded-full text-[11px] ring-1 ring-inset bg-muted text-muted-foreground ring-border">{$t('s3.admin.noUses')}</span>
						{/if}
						{#if service.public_url && service.uses.images}
							<span class="text-[11px] text-muted-foreground">· {$t('s3.admin.viaCdn', { host: host(service.public_url) })}</span>
						{/if}
					</div>

					<div class="mt-3 pt-3 border-t border-border/40 text-xs text-muted-foreground flex flex-wrap items-center gap-x-1.5">
						<span class="inline-block w-1.5 h-1.5 rounded-full {used ? 'bg-emerald-500' : 'bg-muted-foreground/40'}"></span>
						{$t('s3.admin.usedBy')}:
						<span class="text-foreground">{usage.length ? usage.join(' · ') : $t('s3.admin.usedByNone')}</span>
					</div>
					{#if cardResult[service.id]}
						<p class="mt-2 text-xs break-words {cardResult[service.id].ok ? 'text-emerald-700 dark:text-emerald-300' : 'text-destructive'}">{cardResult[service.id].text}</p>
					{/if}
				</article>
			{/each}
		</div>
	{/if}
</div>
