import { useEffect, useId, useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { mudcastApi, type MudcastPolicy } from '../api/mudcast';
import { useToast } from '../hooks/useToast';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { Switch } from './ui/switch';
import { NativeSelect } from './ui/select';

const MAX_DELAY = 3600;

type Toggle = 'combat' | 'prompt' | 'equipment' | 'socials';

const adventure: { key: Toggle; label: string; hint: string }[] = [
  { key: 'combat', label: 'Combat', hint: 'Hits, misses, wounds, deaths, experience and automatic gold awards.' },
  { key: 'prompt', label: 'Prompt', hint: 'Vitals and combat condition. Never what the player is typing.' },
  { key: 'equipment', label: 'Equipment', hint: 'Visible gear.' },
  { key: 'socials', label: 'Socials', hint: 'Built-in socials.' },
];

const scoreHints: Record<MudcastPolicy['score'], string> = {
  off: 'No score output.',
  standard: 'Class, level, combat stats, experience and progress.',
  full: 'Adds wealth and clan details to the standard score.',
};

const sayHints: Record<MudcastPolicy['say'], string> = {
  off: 'No room speech.',
  mine: "The broadcaster’s own room speech. Server aliases and forced commands stay out.",
  everyone: 'Unavailable.',
};
const noConsent = "the server can't yet confirm that another speaker agrees to be broadcast.";

// Until speaker consent exists, neither showing nor saving may include others' speech.
const offered = (p: MudcastPolicy): MudcastPolicy => ({ ...p, say: p.say === 'everyone' ? 'mine' : p.say, channels: false });

function Row({ id, label, hint, children }: { id: string; label: string; hint: string; children: React.ReactNode }) {
  return (
    // A control too wide to sit beside its text wraps below it on a narrow screen.
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 border-t border-rule py-2.5">
      <div className="min-w-36 flex-1">
        <label htmlFor={id} className="text-sm text-ink">{label}</label>
        <p id={`${id}-hint`} className="text-xs text-ink-muted">{hint}</p>
      </div>
      <div className="ml-auto flex shrink-0 items-center gap-2 pt-0.5">{children}</div>
    </div>
  );
}

export function MudcastCard({ onDirtyChange }: { onDirtyChange: (dirty: boolean) => void }) {
  const id = useId();
  const { showToast } = useToast();
  const queryClient = useQueryClient();
  // The base is the policy the draft started from, to catch another save.
  const [edit, setEdit] = useState<{ base: MudcastPolicy; draft: MudcastPolicy } | null>(null);

  const query = useQuery({ queryKey: ['mudcast'], queryFn: mudcastApi.get, retry: false, refetchInterval: 10000 });
  const save = useMutation({
    mutationFn: mudcastApi.save,
    // A poll already in flight must not put the old policy back.
    onMutate: () => queryClient.cancelQueries({ queryKey: ['mudcast'] }),
    onSuccess: (view) => {
      queryClient.setQueryData(['mudcast'], view);
      setEdit(null);
      showToast('Broadcast settings saved. New broadcasts will use them.', 'success');
    },
    onError: (err: Error) => {
      showToast(`Broadcast settings not saved: ${err.message}`, 'error');
      queryClient.invalidateQueries({ queryKey: ['mudcast'] });
    },
  });

  const view = query.data;
  const policy = edit?.draft ?? (view && offered(view.policy));
  const dirty = edit !== null;

  useEffect(() => {
    onDirtyChange(dirty);
    return () => onDirtyChange(false);
  }, [dirty, onDirtyChange]);

  const heading = (
    <h2 id={`${id}-title`} className="text-base font-semibold text-ink">MUDcast broadcasting</h2>
  );

  if (!view || !policy) {
    return (
      <section className="border border-rule bg-paper-deep p-4" aria-labelledby={`${id}-title`}>
        {heading}
        {query.isError ? (
          <div role="alert" className="mt-2 text-sm text-accent">
            Broadcast settings unavailable: {query.error.message}{' '}
            <Button variant="outline" size="sm" onClick={() => query.refetch()}>Try again</Button>
          </div>
        ) : (
          <p role="status" className="mt-2 text-sm text-ink-muted">Loading broadcast settings…</p>
        )}
      </section>
    );
  }

  const locked = view.live > 0 || view.pairing > 0;
  const disabled = locked || save.isPending;
  const stale = dirty && JSON.stringify(edit.base) !== JSON.stringify(view.policy);
  const delayValid = Number.isInteger(policy.delay_sec) && policy.delay_sec >= 0 && policy.delay_sec <= MAX_DELAY;

  const change = (patch: Partial<MudcastPolicy>) =>
    setEdit((prev) => {
      const base = prev?.base ?? view.policy;
      const draft = { ...(prev?.draft ?? offered(base)), ...patch };
      // Putting every value back leaves nothing to save.
      return JSON.stringify(offered(base)) === JSON.stringify(draft) ? null : { base, draft };
    });

  const toggle = (key: Toggle | 'enabled', label: string, hint: string) => (
    <Row key={key} id={`${id}-${key}`} label={label} hint={hint}>
      <span className="w-7 text-right text-xs text-ink-muted" aria-hidden="true">{policy[key] ? 'On' : 'Off'}</span>
      <Switch id={`${id}-${key}`} aria-describedby={`${id}-${key}-hint`} checked={policy[key]} disabled={disabled}
        onCheckedChange={(checked) => change({ [key]: checked })} />
    </Row>
  );

  return (
    <section className="border border-rule bg-paper-deep p-4" aria-labelledby={`${id}-title`}>
      <header className="mb-2 flex flex-wrap items-baseline justify-between gap-2">
        {heading}
        <p role="status" className="font-mono text-xs text-ink-muted">{view.live} live · {view.pairing} pairing</p>
      </header>
      <p className="mb-3 max-w-prose text-xs text-ink-muted">
        Sets the most a player's broadcast may include. Each player still has to start their own broadcast and can share less.
        This does not change what anyone sees in the game.
      </p>

      {!view.configured && (
        <p className="mb-3 border border-rule bg-paper p-3 text-sm" role="note">
          This server has no MUDcast hub configured, so nobody can broadcast yet.
        </p>
      )}
      {locked && (
        <p className="mb-3 border border-ink bg-paper p-3 text-sm" role="status">
          Settings are locked while a broadcast is live or pairing. They unlock when every broadcast has ended.
        </p>
      )}

      <form onSubmit={(event) => { event.preventDefault(); if (dirty && delayValid && !disabled && !stale) save.mutate(policy); }}>
        <div className="grid grid-cols-1 gap-x-8 xl:grid-cols-2">
          <fieldset className="min-w-0">
            <legend className="py-2 text-sm font-semibold">Broadcasts</legend>
            {toggle('enabled', 'Allow broadcasting', 'Lets players start a broadcast.')}
            <Row id={`${id}-delay`} label="Delay (seconds)" hint={`How far viewers run behind the game, 0 to ${MAX_DELAY}. A minimum set on the server still applies.`}>
              <Input id={`${id}-delay`} type="number" min={0} max={MAX_DELAY} step={1} inputMode="numeric"
                className="w-24 text-right font-mono" disabled={disabled} aria-invalid={!delayValid}
                aria-describedby={`${id}-delay-hint${delayValid ? '' : ` ${id}-delay-error`}`}
                value={Number.isNaN(policy.delay_sec) ? '' : policy.delay_sec}
                onChange={(e) => change({ delay_sec: e.target.value === '' ? Number.NaN : Number(e.target.value) })} />
            </Row>
            {!delayValid && (
              <p id={`${id}-delay-error`} role="alert" className="pb-2 text-sm text-accent">Enter a whole number from 0 to {MAX_DELAY}.</p>
            )}
          </fieldset>

          <fieldset className="min-w-0">
            <legend className="py-2 text-sm font-semibold">Adventure</legend>
            {adventure.map((item) => toggle(item.key, item.label, item.hint))}
            <Row id={`${id}-score`} label="Score" hint={scoreHints[policy.score]}>
              <NativeSelect id={`${id}-score`} aria-describedby={`${id}-score-hint`} value={policy.score} disabled={disabled}
                onChange={(e) => change({ score: e.target.value as MudcastPolicy['score'] })}>
                <option value="off">Off</option>
                <option value="standard">Standard</option>
                <option value="full">Full</option>
              </NativeSelect>
            </Row>
          </fieldset>

          <fieldset className="min-w-0 xl:col-span-2">
            <legend className="py-2 text-sm font-semibold">Speech and channels</legend>
            <Row id={`${id}-say`} label="Room speech" hint={`${sayHints[policy.say]} Everyone is unavailable: ${noConsent}`}>
              <NativeSelect id={`${id}-say`} aria-describedby={`${id}-say-hint`} value={policy.say} disabled={disabled}
                onChange={(e) => change({ say: e.target.value as MudcastPolicy['say'] })}>
                <option value="off">Off</option>
                <option value="mine">Mine</option>
                <option value="everyone" disabled>Everyone (unavailable)</option>
              </NativeSelect>
            </Row>
            <Row id={`${id}-channels`} label="Public channels" hint={`Unavailable: ${noConsent}`}>
              <span className="w-7 text-right text-xs text-ink-muted" aria-hidden="true">Off</span>
              <Switch id={`${id}-channels`} aria-describedby={`${id}-channels-hint`} checked={false} disabled />
            </Row>
          </fieldset>
        </div>

        <p className="border-t border-rule py-2.5 text-xs text-ink-muted">
          <strong className="text-ink">Never broadcast:</strong> tells, replies, whispers, group and clan chat, mail, private
          notes, staff traffic, logins and passwords, editor text and administrative output.
        </p>

        {stale && (
          <p role="alert" className="mb-2 border border-accent p-3 text-sm text-accent">
            These settings were changed elsewhere. Discard your edits to load the saved values.
          </p>
        )}
        {save.isError && dirty && (
          <p role="alert" className="mb-2 border border-accent p-3 text-sm text-accent">Not saved: {save.error.message}</p>
        )}
        {query.isError && (
          <p role="alert" className="mb-2 text-sm text-accent">Live status could not be refreshed: {query.error.message}</p>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2">
          {dirty && <span className="mr-auto text-sm text-ink-muted">Unsaved broadcast settings</span>}
          <Button type="button" variant="outline" disabled={!dirty || save.isPending}
            onClick={() => { setEdit(null); save.reset(); }}>Discard broadcast edits</Button>
          <Button type="submit" disabled={!dirty || !delayValid || disabled || stale}>
            {save.isPending ? 'Saving…' : 'Save broadcast settings'}
          </Button>
        </div>
      </form>
    </section>
  );
}
