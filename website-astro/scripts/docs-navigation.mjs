import { commandGroups } from './command-taxonomy.mjs';
import { readdirSync } from 'node:fs';
import docsRedirects from './docs-redirects.json' with { type: 'json' };
import observerPackage from '../../observer/frontend/package.json' with { type: 'json' };
export { docsRedirects };
export const observerVersion = 'v' + observerPackage.version;
export const observerApiDescription = 'Look up the Dark Pawns Observer read-only HTTP requests, grant permissions, event stream and history pages for the v1 review build.';
const versions = readdirSync(new URL('../../docs/releases/', import.meta.url)).filter((f) => /^v\d+\.\d+\.\d+\.md$/.test(f)).sort((a,b) => b.localeCompare(a, undefined, { numeric: true }));
export const latestRelease = versions[0].slice(0, -3);
const link = (label, slug) => ({ label, link: slug ? '/docs/' + slug + '/' : '/docs/' });
export function sidebar(apiGroups = []) {
  return [
    link('Overview', ''),
    { label: 'Play', collapsed: false, items: [link('Your first hour','play/first-hour'), link('Connect a MUD client','play/connect-client'), link('Play in Mudlet','play/mudlet'), link('Directions','play/directions'), link('Color','play/color'), link('Watch a game with Observer','play/observer')] },
    { label: 'Support', collapsed: false, items: [link('Get help','support'),link("Can't connect or sign in",'support/cannot-connect'),link('Accessibility','support/accessibility')] },
    { label: 'Host', collapsed: false, items: [link('Hosting at a glance','host/hosting-overview'),link('Install Dark Pawns','host/install'), link('Your first login','host/first-login'),link('The admin console','host/admin-console'),link('Dashboard and logs','host/dashboard-and-logs'),link('Player management','host/player-management'),link('Notifications','host/notifications'),link('Message of the day','host/motd-editor'),link('Configuration','host/admin-configuration'),link('Enable Observer','host/observer'), link("Observer can’t connect",'host/observer-troubleshooting'),link('Update your server','host/update-server'),link("Players can't connect",'host/players-cannot-connect')] },
    { label: 'Build', items: [link('Run a local server','build/local-server'),link('Edit rooms','build/edit-rooms'),link('Edit objects','build/edit-objects'),link('Edit mobs','build/edit-mobs'),link('Edit zones','build/edit-zones'),link('Edit Lua scripts','build/edit-lua-scripts')] },
    { label: 'Reference', items: [link('Glossary','reference/glossary'), link('Observer events and replay','reference/observer'), { label: 'Commands', items: [link('All command groups','reference/commands'), ...commandGroups().map(group => link(group.title, 'reference/commands/'+group.slug))] }, ...apiGroups] },
    { label: 'Project', items: [link('Architecture','project/architecture'),link('Contributing','project/contributing'),link('Port fidelity','project/port-fidelity')] },
    { label: 'Releases', items: [link('All releases','releases'), ...versions.map((f) => link(f.slice(0,-3), 'releases/'+f.slice(0,-3).replaceAll('.','-')))] },
  ];
}
