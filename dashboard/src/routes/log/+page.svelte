<script lang="ts">
	import { resolve } from '$app/paths';
	import { auth } from '#lib/auth.svelte.ts';
	import { exportLog, refusal, type LogFile } from '#lib/backup.ts';
	import { data } from '#lib/data.svelte.ts';
	import { fmt, t } from '#lib/i18n.svelte.ts';
	import Icon from '#lib/Icon.svelte';
	import { logPeriod, recent } from '#lib/logperiod.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const start = recent(24, new Date());
	let from = $state(start.from);
	let to = $state(start.to);
	/** The number of the chosen room, empty for all. */
	let room = $state('');
	let hideNames = $state(false);
	const zones = $derived(room === '' ? [] : [Number(room)]);
	const rooms = $derived(data.zones?.declared ?? []);
	const period = $derived(logPeriod(from, to));
	const since = $derived(data.health?.logSinceUnix);
	let busy = $state(false);
	let failure = $state<string | null>(null);
	let file = $state<LogFile | null>(null);

	async function preview() {
		if (!period) return;
		busy = true;
		failure = null;
		file = null;
		const asked = JSON.stringify([period, zones, hideNames]);
		try {
			const result = await exportLog({ ...period, zones, hideNames }, { token: () => auth.token });
			// A choice that changed while the log loaded would not match the text.
			if (asked === JSON.stringify([period, zones, hideNames])) file = result;
		} catch (error) {
			const why = refusal(error);
			failure =
				why === 'admin'
					? t('settings.log.adminOnly')
					: why === 'token'
						? t('settings.log.needsToken')
						: error instanceof Error
							? error.message
							: String(error);
		} finally {
			busy = false;
		}
	}

	/** Saves the text of the preview itself, so the file never holds more than the user saw. */
	function download() {
		if (!file) return;
		const href = URL.createObjectURL(new Blob([file.text], { type: 'text/plain' }));
		const link = document.createElement('a');
		link.href = href;
		link.download = file.name;
		document.body.append(link);
		link.click();
		link.remove();
		setTimeout(() => URL.revokeObjectURL(href), 10_000);
		toasts.push('ok', t('settings.log.downloaded', { name: file.name }));
	}
</script>

<section class="page compact" data-testid="log-export">
	<a class="back small" href={resolve('/settings')}><Icon name="back" size={16} />{t('settings.title')}</a>
	<h1>{t('settings.log')}</h1>
	<p class="note">{t('settings.log.about')}</p>
	{#if failure}
		<p class="notice tone-fault" role="alert" data-testid="log-error"><Icon name="fault" /><span>{failure}</span></p>
	{/if}
	<div class="range">
		<label class="when">
			<span>{t('settings.log.from')}</span>
			<input class="input num" type="datetime-local" bind:value={from} oninput={() => (file = null)} aria-invalid={!period} data-testid="log-from" />
		</label>
		<label class="when">
			<span>{t('settings.log.to')}</span>
			<input class="input num" type="datetime-local" bind:value={to} oninput={() => (file = null)} aria-invalid={!period} data-testid="log-to" />
		</label>
		{#if rooms.length > 0}
			<label class="when">
				<span>{t('settings.log.room')}</span>
				<select class="input" bind:value={room} onchange={() => (file = null)} data-testid="log-room">
					<option value="">{t('settings.log.allRooms')}</option>
					{#each rooms as z (z.number)}
						<option value={String(z.number)}>{z.name}</option>
					{/each}
				</select>
			</label>
		{/if}
	</div>
	{#if !period}
		<p class="notice tone-warning" role="alert"><Icon name="warning" /><span>{t('settings.log.order')}</span></p>
	{/if}
	<label class="check">
		<input type="checkbox" bind:checked={hideNames} onchange={() => (file = null)} data-testid="log-hide-names" />
		{t('settings.log.hideNames')}
	</label>
	{#if since}
		<p class="note">{t('settings.log.since', { time: fmt.dateTime(since * 1000) })}</p>
	{/if}
	{#if room !== ''}
		<p class="note">{t('settings.log.general')}</p>
	{/if}
	<div class="actions">
		<button class="btn" type="button" onclick={preview} disabled={busy || !period}>{busy ? t('state.loading') : t('settings.log.preview')}</button>
		{#if file}
			<button class="btn primary" type="button" onclick={download}>{t('settings.log.download')}</button>
		{/if}
	</div>
	{#if file}
		<p class="notice tone-warning" role="status"><Icon name="warning" /><span>{t('settings.log.check')}</span></p>
		<!-- svelte-ignore a11y_no_noninteractive_tabindex (a keyboard must scroll the text) -->
		<pre tabindex="0" aria-label={t('settings.log.preview')} data-testid="log-preview">{file.text}</pre>
	{/if}
</section>

<style>
	.compact {
		gap: 0.75rem;
	}

	.back {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		justify-self: start;
		text-decoration: none;
	}

	.note {
		margin: 0 0.25rem;
	}

	.range {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 17rem), 1fr));
		gap: 0.5rem 1.25rem;
	}

	.when {
		display: grid;
		grid-template-columns: 3.5rem minmax(0, 1fr);
		align-items: center;
		color: var(--text-muted);
		font-size: var(--text-small-size);
		font-weight: var(--weight-medium);
	}

	.range .input {
		width: 100%;
		min-width: 0;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.actions button {
		flex: 1 1 10rem;
	}

	pre {
		max-height: max(24rem, 65vh);
		margin: 0;
		padding: 0.875rem;
		overflow: auto;
		border: 1px solid var(--border);
		border-radius: 0.75rem;
		font-size: 0.75rem;
		line-height: 1.5;
	}
</style>
