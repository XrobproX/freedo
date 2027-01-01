<script lang="ts">
	import { auth } from './auth.svelte.ts';
	import { exportLog, refusal, type LogFile } from './backup.ts';
	import { t } from './i18n.svelte.ts';
	import Icon from './Icon.svelte';
	import { toasts } from './toast.svelte.ts';

	const periods = [6, 24, 48];
	let hours = $state(24);
	let busy = $state(false);
	let failure = $state<string | null>(null);
	let file = $state<LogFile | null>(null);

	function choose(value: number) {
		hours = value;
		file = null;
	}

	async function preview() {
		busy = true;
		failure = null;
		file = null;
		const asked = hours;
		try {
			const result = await exportLog(asked, { token: () => auth.token });
			if (asked === hours) file = result;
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

<section class="section" aria-labelledby="log-title" data-testid="log-export">
	<div class="section-head"><h2 id="log-title">{t('settings.log')}</h2></div>
	<p class="note">{t('settings.log.about')}</p>
	{#if failure}
		<p class="notice tone-fault" role="alert" data-testid="log-error"><Icon name="fault" /><span>{failure}</span></p>
	{/if}
	<fieldset>
		<legend class="sr-only">{t('settings.log.period')}</legend>
		<div class="segmented">
			{#each periods as period (period)}
				<label>
					<input type="radio" name="log-period" checked={hours === period} onchange={() => choose(period)} />
					{t('settings.log.hours', { n: period })}
				</label>
			{/each}
		</div>
	</fieldset>
	<div class="actions">
		<button class="btn" type="button" onclick={preview} disabled={busy}>{busy ? t('state.loading') : t('settings.log.preview')}</button>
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

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.actions button {
		flex: 1 1 10rem;
	}

	pre {
		max-height: 24rem;
		margin: 0;
		padding: 0.875rem;
		overflow: auto;
		border: 1px solid var(--border);
		border-radius: 0.75rem;
		font-size: 0.75rem;
		line-height: 1.5;
	}
</style>
