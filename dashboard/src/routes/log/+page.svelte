<script lang="ts">
	import { resolve } from '$app/paths';
	import { auth } from '#lib/auth.svelte.ts';
	import { exportLog, refusal, type LogFile } from '#lib/backup.ts';
	import { data } from '#lib/data.svelte.ts';
	import { fmt, t } from '#lib/i18n.svelte.ts';
	import Icon from '#lib/Icon.svelte';
	import { logPeriod, recent } from '#lib/logperiod.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const periods = [6, 24, 48];
	const start = recent(24, new Date());
	let from = $state(start.from);
	let to = $state(start.to);
	/** The quick choice that filled the fields, null after a change by hand. */
	let hours = $state<number | null>(24);
	let zones = $state<number[]>([]);
	const rooms = $derived(data.zones?.declared ?? []);
	const period = $derived(logPeriod(from, to));
	const since = $derived(data.health?.logSinceUnix);
	let busy = $state(false);
	let failure = $state<string | null>(null);
	let file = $state<LogFile | null>(null);

	function choose(value: number) {
		({ from, to } = recent(value, new Date()));
		hours = value;
		file = null;
	}

	function edited() {
		hours = null;
		file = null;
	}

	function toggle(zone: number) {
		zones = zones.includes(zone) ? zones.filter((n) => n !== zone) : [...zones, zone].sort((a, b) => a - b);
		file = null;
	}

	function allRooms() {
		zones = [];
		file = null;
	}

	async function preview() {
		if (!period) return;
		busy = true;
		failure = null;
		file = null;
		const asked = JSON.stringify([period, zones]);
		try {
			const result = await exportLog({ ...period, zones }, { token: () => auth.token });
			// A choice that changed while the log loaded would not match the text.
			if (asked === JSON.stringify([period, zones])) file = result;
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

<section class="page" data-testid="log-export">
	<a class="back small" href={resolve('/settings')}><Icon name="back" size={16} />{t('settings.title')}</a>
	<h1>{t('settings.log')}</h1>
	<p class="note">{t('settings.log.about')}</p>
	{#if failure}
		<p class="notice tone-fault" role="alert" data-testid="log-error"><Icon name="fault" /><span>{failure}</span></p>
	{/if}
	<fieldset>
		<legend class="sr-only">{t('settings.log.period')}</legend>
		<div class="segmented">
			{#each periods as n (n)}
				<label>
					<input type="radio" name="log-period" checked={hours === n} onchange={() => choose(n)} />
					{t('settings.log.hours', { n })}
				</label>
			{/each}
		</div>
	</fieldset>
	<div class="range">
		<label class="field">
			<span>{t('settings.log.from')}</span>
			<input class="input num" type="datetime-local" bind:value={from} oninput={edited} aria-invalid={!period} data-testid="log-from" />
		</label>
		<label class="field">
			<span>{t('settings.log.to')}</span>
			<input class="input num" type="datetime-local" bind:value={to} oninput={edited} aria-invalid={!period} data-testid="log-to" />
		</label>
	</div>
	{#if !period}
		<p class="notice tone-warning" role="alert"><Icon name="warning" /><span>{t('settings.log.order')}</span></p>
	{/if}
	{#if since}
		<p class="note">{t('settings.log.since', { time: fmt.dateTime(since * 1000) })}</p>
	{/if}
	{#if rooms.length > 0}
		<fieldset data-testid="log-rooms">
			<legend>{t('settings.log.rooms')}</legend>
			<div class="rooms">
				<label class="check"><input type="checkbox" checked={zones.length === 0} onchange={(e) => { allRooms(); e.currentTarget.checked = true; }} />{t('settings.log.allRooms')}</label>
				{#each rooms as room (room.number)}
					<label class="check"><input type="checkbox" checked={zones.includes(room.number)} onchange={() => toggle(room.number)} />{room.name}</label>
				{/each}
			</div>
		</fieldset>
		{#if zones.length > 0}<p class="note">{t('settings.log.general')}</p>{/if}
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
	.back {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		justify-self: start;
		text-decoration: none;
	}

	fieldset {
		display: grid;
		margin: 0;
		padding: 0;
		border: 0;
	}

	.note {
		margin: 0 0.25rem;
	}

	.segmented {
		display: grid;
		justify-self: stretch;
		grid-template-columns: repeat(3, minmax(0, 1fr));
	}

	legend {
		padding: 0 0.25rem;
		color: var(--text-muted);
		font-size: var(--text-small-size);
		font-weight: var(--weight-medium);
	}

	.range {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr));
		gap: 0.5rem;
	}

	.range .input {
		width: 100%;
		min-width: 0;
	}

	.rooms {
		display: flex;
		flex-wrap: wrap;
		gap: 0 1.25rem;
		padding: 0 0.25rem;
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
