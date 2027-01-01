import { Button } from '../components/ui/button';
import { Input } from '../components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '../components/ui/select';
import { Table, TableHeader, TableBody, TableRow, TableHead, TableCell } from '../components/ui/table';
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type AgentStatus, type Finding } from '../api/client';
import { useToast } from '../hooks/useToast';
import { AGENT_STATUSES, FINDING_SEVERITIES, FINDING_SOURCES, FINDING_STATUSES } from '../lib/agentVocabulary';

function timeAgo(dateStr: string): string {
  const now = new Date();
  const date = new Date(dateStr);
  const diffMs = now.getTime() - date.getTime();
  const diffMin = Math.floor(diffMs / 60000);
  if (diffMin < 1) return 'just now';
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  return `${diffDay}d ago`;
}

// Statuses are stored as free strings, so a value outside the offered list
// has no item to portal into the trigger; show the raw value instead.
function statusLabel(options: readonly { value: string; label: string }[], value: string): string {
  return options.find((option) => option.value === value)?.label ?? value;
}

function AgentCard({ agent, onStatus }: { agent: AgentStatus; onStatus: (agentID: string, status: string) => void }) {
  const statusColor =
    agent.status === 'active'
      ? 'bg-online'
      : agent.status === 'error'
        ? 'bg-accent'
        : 'bg-paper-deep';

  return (
    <div className="bg-paper-deep rounded-none border border-rule p-5">
      <div className="flex items-center gap-3 mb-3">
        <div className={`w-3 h-3 rounded-none ${statusColor}`} />
        <h3 className="text-lg font-bold text-ink">{agent.name}</h3>
      </div>
      <div className="space-y-1 text-sm">
        <div className="text-ink-muted">
          <span className="text-ink-muted">Status:</span>{' '}
          <span className={agent.status === 'active' ? 'text-online' : agent.status === 'error' ? 'text-accent' : 'text-ink-muted'}>
            {agent.status}
          </span>
        </div>
        <div className="text-ink-muted">
          <span className="text-ink-muted">Model:</span>{' '}
          <span className="text-ink font-mono text-xs">{agent.model}</span>
        </div>
        <div className="text-ink-muted">
          <span className="text-ink-muted">Role:</span>{' '}
          <span className="text-ink-muted">{agent.description}</span>
        </div>
        <div className="text-ink-muted">
          <span className="text-ink-muted">Last run:</span>{' '}
          <span className="text-ink-muted">{timeAgo(agent.last_run)}</span>
        </div>
      </div>
      <div className="mt-4 text-xs text-ink-muted">
        <span className="mb-1 block">Set status</span>
        <Select value={agent.status} onValueChange={(value) => onStatus(agent.agent_id, value)}>
          <SelectTrigger aria-label={`Set status for ${agent.name}`} size="sm" className="w-full bg-paper text-xs text-ink">
            <SelectValue>{statusLabel(AGENT_STATUSES, agent.status)}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {AGENT_STATUSES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
          </SelectContent>
        </Select>
      </div>
    </div>
  );
}

const severityStyles: Record<string, string> = {
  critical: 'bg-paper-deep text-accent border-accent',
  high: 'bg-paper-deep text-ink-muted border-rule',
  medium: 'bg-paper-deep text-ink-muted border-rule',
  low: 'bg-paper text-ink-muted border-rule',
};

const statusStyles: Record<string, string> = {
  open: 'bg-paper-deep text-ink-muted',
  confirmed: 'bg-paper-deep text-ink-muted',
  rejected: 'bg-paper text-ink-muted',
  fixed: 'bg-paper-deep text-ink',
};

function FindingRow({ finding, onStatus }: { finding: Finding; onStatus: (id: number, status: string) => void }) {
  return (
    <TableRow className="border-b border-rule hover:bg-paper transition-colors">
      <TableCell className="px-4 py-3">
        <span className={`inline-block px-2 py-0.5 rounded-[2px] text-xs font-medium border ${severityStyles[finding.severity] || 'bg-paper text-ink-muted'}`}>
          {finding.severity.toUpperCase()}
        </span>
      </TableCell>
      <TableCell className="px-4 py-3 text-ink font-mono text-sm">{finding.title}</TableCell>
      <TableCell className="px-4 py-3 text-ink-muted font-mono text-xs">{finding.file}:{finding.line}</TableCell>
      <TableCell className="px-4 py-3">
        <span className={`inline-block px-2 py-0.5 rounded-[2px] text-xs font-medium ${statusStyles[finding.status] || 'bg-paper text-ink-muted'}`}>
          {finding.status}
        </span>
      </TableCell>
      <TableCell className="px-4 py-3 text-ink-muted text-xs">{finding.source}</TableCell>
      <TableCell className="px-4 py-3">
        <Select value={finding.status} onValueChange={(value) => onStatus(finding.id, value)}>
          <SelectTrigger aria-label={`Set status for ${finding.title}`} size="sm" className="bg-paper text-xs text-ink">
            <SelectValue>{statusLabel(FINDING_STATUSES, finding.status)}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {FINDING_STATUSES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
          </SelectContent>
        </Select>
      </TableCell>
    </TableRow>
  );
}

export function AgentsPage() {
  const queryClient = useQueryClient();
  const { showToast } = useToast();
  const [filterSource, setFilterSource] = useState('');
  const [filterStatus, setFilterStatus] = useState('');
  const [filterSeverity, setFilterSeverity] = useState('');
  const emptyFinding = { source: 'reek', severity: 'medium', title: '', file: '', line: 0, description: '' };
  const [newFinding, setNewFinding] = useState(emptyFinding);
  const [newTriage, setNewTriage] = useState({ date: new Date().toISOString().slice(0, 10), confirmed: 0, rejected: 0, pending: 0, summary: '' });
  const failed = (what: string) => (error: Error) => showToast(`${what} failed: ${error.message}`, 'error');
  const statusMutation = useMutation({
    mutationFn: ({ agentID, status }: { agentID: string; status: string }) => api.updateAgentStatus({ agent_id: agentID, status }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['agents'] }),
    onError: failed('Agent status update'),
  });
  const findingStatusMutation = useMutation({
    mutationFn: ({ id, status }: { id: number; status: string }) => api.updateFinding(id, { status }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['findings'] }),
    onError: failed('Finding update'),
  });
  const findingCreateMutation = useMutation({
    mutationFn: () => api.createFinding(newFinding),
    onSuccess: () => {
      setNewFinding({ ...emptyFinding, source: newFinding.source, severity: newFinding.severity });
      queryClient.invalidateQueries({ queryKey: ['findings'] });
      showToast('Finding added', 'success');
    },
    onError: failed('Adding the finding'),
  });
  const triageCreateMutation = useMutation({
    mutationFn: () => api.createTriageSummary(newTriage),
    onSuccess: () => {
      setNewTriage({ ...newTriage, confirmed: 0, rejected: 0, pending: 0, summary: '' });
      queryClient.invalidateQueries({ queryKey: ['triageSummaries'] });
      showToast('Triage summary added', 'success');
    },
    onError: failed('Adding the triage summary'),
  });

  const { data: agents, isLoading: agentsLoading } = useQuery({
    queryKey: ['agents'],
    queryFn: api.agents,
    refetchInterval: 30000,
  });

  const { data: findings, isLoading: findingsLoading, error: findingsError } = useQuery({
    queryKey: ['findings', filterStatus, filterSeverity, filterSource],
    queryFn: () => api.findings({ status: filterStatus || undefined, severity: filterSeverity || undefined, source: filterSource || undefined }),
    refetchInterval: 30000,
  });

  const { data: triages, isLoading: triagesLoading } = useQuery({
    queryKey: ['triageSummaries'],
    queryFn: api.triageSummaries,
  });

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold text-ink">AI Agents</h1>

      {/* Agent Cards */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        {agentsLoading ? (
          <>
            <div className="bg-paper-deep rounded-none border border-rule p-5 animate-pulse">
              <div className="h-6 w-32 bg-paper rounded-[2px] mb-3" />
              <div className="space-y-2">
                <div className="h-4 w-48 bg-paper rounded-[2px]" />
                <div className="h-4 w-40 bg-paper rounded-[2px]" />
              </div>
            </div>
            <div className="bg-paper-deep rounded-none border border-rule p-5 animate-pulse">
              <div className="h-6 w-24 bg-paper rounded-[2px] mb-3" />
              <div className="space-y-2">
                <div className="h-4 w-44 bg-paper rounded-[2px]" />
                <div className="h-4 w-36 bg-paper rounded-[2px]" />
              </div>
            </div>
          </>
        ) : (
          agents?.map((agent) => (
            <AgentCard key={agent.agent_id} agent={agent} onStatus={(agentID, status) => statusMutation.mutate({ agentID, status })} />
          ))
        )}
      </div>

      {/* Findings Feed */}
      <div className="bg-paper-deep rounded-none border border-rule overflow-hidden">
        <div className="px-4 py-3 border-b border-rule flex items-center justify-between">
          <h2 className="text-sm font-medium text-ink-muted">Findings Feed</h2>
          <div className="flex flex-wrap gap-2">
            <Select value={filterSource || 'all'} onValueChange={(value) => setFilterSource(value === 'all' ? '' : value)}>
              <SelectTrigger aria-label="Filter by source" size="sm" className="bg-paper text-xs text-ink">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">Source: All</SelectItem>
                {FINDING_SOURCES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
            <Select value={filterSeverity || 'all'} onValueChange={(value) => setFilterSeverity(value === 'all' ? '' : value)}>
              <SelectTrigger aria-label="Filter by severity" size="sm" className="bg-paper text-xs text-ink">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">Severity: All</SelectItem>
                {FINDING_SEVERITIES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
            <Select value={filterStatus || 'all'} onValueChange={(value) => setFilterStatus(value === 'all' ? '' : value)}>
              <SelectTrigger aria-label="Filter by status" size="sm" className="bg-paper text-xs text-ink">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">Status: All</SelectItem>
                {FINDING_STATUSES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
          </div>
        </div>
        <form onSubmit={(event) => { event.preventDefault(); findingCreateMutation.mutate(); }} className="grid gap-2 border-b border-rule bg-paper p-3 md:grid-cols-[8rem_8rem_1fr_1fr_6rem_auto]" aria-label="Add a finding">
          <Select value={newFinding.source} onValueChange={(value) => setNewFinding({ ...newFinding, source: value })}>
            <SelectTrigger aria-label="Source" className="w-full bg-paper-deep text-xs text-ink">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {FINDING_SOURCES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
            </SelectContent>
          </Select>
          <Select value={newFinding.severity} onValueChange={(value) => setNewFinding({ ...newFinding, severity: value })}>
            <SelectTrigger aria-label="Severity" className="w-full bg-paper-deep text-xs text-ink">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {FINDING_SEVERITIES.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
            </SelectContent>
          </Select>
          <Input required aria-label="Title" placeholder="Finding title" value={newFinding.title} onChange={(event) => setNewFinding({ ...newFinding, title: event.target.value })} className="border border-rule bg-paper-deep px-2 py-2 text-xs text-ink" />
          <Input aria-label="File" placeholder="pkg/path/file.go" value={newFinding.file} onChange={(event) => setNewFinding({ ...newFinding, file: event.target.value })} className="border border-rule bg-paper-deep px-2 py-2 font-mono text-xs text-ink" />
          <Input type="number" min="0" aria-label="Line" value={newFinding.line} onChange={(event) => setNewFinding({ ...newFinding, line: Number(event.target.value) })} className="border border-rule bg-paper-deep px-2 py-2 text-xs text-ink" />
          <Button variant="ghost" size="plain" type="submit" disabled={findingCreateMutation.isPending} className="border border-accent bg-accent px-3 py-2 text-xs font-semibold uppercase tracking-wider text-paper hover:bg-accent-deep disabled:opacity-40">Add finding</Button>
        </form>

        {findingsLoading ? (
          <div className="p-6 text-center text-ink-muted animate-pulse">Loading findings...</div>
        ) : findingsError ? (
          <div className="p-6 text-center text-accent text-sm">
            Failed to load findings
          </div>
        ) : findings && findings.length > 0 ? (
          <Table className="w-full">
            <TableHeader>
              <TableRow className="border-b border-rule text-xs text-ink-muted uppercase tracking-wider">
                <TableHead className="text-left px-4 py-3">Severity</TableHead>
                <TableHead className="text-left px-4 py-3">Title</TableHead>
                <TableHead className="text-left px-4 py-3">Location</TableHead>
                <TableHead className="text-left px-4 py-3">Status</TableHead>
                <TableHead className="text-left px-4 py-3">Source</TableHead>
                <TableHead className="text-left px-4 py-3">Set status</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {findings.map((finding) => (
                <FindingRow key={finding.id} finding={finding} onStatus={(id, status) => findingStatusMutation.mutate({ id, status })} />
              ))}
            </TableBody>
          </Table>
        ) : (
          <div className="p-6 text-center text-ink-muted text-sm">
            No findings yet. Reek and Daeron will populate these via API.
          </div>
        )}
      </div>

      {/* Triage Summaries */}
      <div className="bg-paper-deep rounded-none border border-rule overflow-hidden">
        <div className="px-4 py-3 border-b border-rule">
          <h2 className="text-sm font-medium text-ink-muted">Triage Summaries</h2>
        </div>
        <form onSubmit={(event) => { event.preventDefault(); triageCreateMutation.mutate(); }} className="grid gap-2 border-b border-rule bg-paper p-3 md:grid-cols-[10rem_6rem_6rem_6rem_1fr_auto]" aria-label="Add a triage summary">
          <Input type="date" required aria-label="Date" value={newTriage.date} onChange={(event) => setNewTriage({ ...newTriage, date: event.target.value })} className="border border-rule bg-paper-deep px-2 py-2 text-xs text-ink" />
          {(['confirmed', 'rejected', 'pending'] as const).map((field) => (
            <Input key={field} type="number" min="0" aria-label={field} placeholder={field} value={newTriage[field]} onChange={(event) => setNewTriage({ ...newTriage, [field]: Number(event.target.value) })} className="border border-rule bg-paper-deep px-2 py-2 text-xs text-ink" />
          ))}
          <Input aria-label="Summary" placeholder="Summary" value={newTriage.summary} onChange={(event) => setNewTriage({ ...newTriage, summary: event.target.value })} className="border border-rule bg-paper-deep px-2 py-2 text-xs text-ink" />
          <Button variant="ghost" size="plain" type="submit" disabled={triageCreateMutation.isPending} className="border border-accent bg-accent px-3 py-2 text-xs font-semibold uppercase tracking-wider text-paper hover:bg-accent-deep disabled:opacity-40">Add summary</Button>
        </form>

        {triagesLoading ? (
          <div className="p-6 text-center text-ink-muted animate-pulse">Loading triage summaries...</div>
        ) : triages && triages.length > 0 ? (
          <div className="divide-y divide-rule">
            {[...triages].reverse().map((triage) => (
              <div key={triage.id} className="px-4 py-3 hover:bg-paper transition-colors">
                <div className="flex items-center gap-3 mb-1">
                  <span className="text-sm font-mono text-ink">{triage.date}</span>
                  <span className="text-xs text-online">{triage.confirmed} confirmed</span>
                  <span className="text-xs text-accent">{triage.rejected} rejected</span>
                  {triage.pending > 0 && (
                    <span className="text-xs text-ink-muted">{triage.pending} pending</span>
                  )}
                </div>
                {triage.summary && (
                  <div className="text-xs text-ink-muted">{triage.summary}</div>
                )}
              </div>
            ))}
          </div>
        ) : (
          <div className="p-6 text-center text-ink-muted text-sm">
            No triage summaries yet. Daeron will post daily summaries here.
          </div>
        )}
      </div>
    </div>
  );
}
