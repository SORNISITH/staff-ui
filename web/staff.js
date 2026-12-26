const set = JSON.parse(document.getElementById('settings').textContent);
const $ = id => document.getElementById(id);
const t = (text, values = {}) => (set.texts[text] || text).replace(/\{(\w+)\}/g, (all, name) => values[name] ?? all);
const h = (tag, props, ...children) => { const e = Object.assign(document.createElement(tag), props); e.append(...children.flat().filter(c => c || c === 0)); return e; };
const api = async (method, path, body) => {
  const r = await fetch(set.api + path, { method, headers: { Accept: 'application/json', ...(body && { 'Content-Type': 'application/json' }) }, body: body && JSON.stringify(body) });
  if (r.status === 401) { location.href = set.login; return new Promise(() => {}); }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || t('Something went wrong, try again'));
  return data;
};
let timer;
const say = (text, bad) => { const n = $('note'); n.textContent = text; n.className = bad ? 'error' : ''; n.hidden = false; clearTimeout(timer); timer = setTimeout(() => { n.hidden = true; }, bad ? 9000 : 3000); };
// run: does one change, then shows the new lists.
const run = (work, done) => async e => {
  e?.preventDefault?.();
  if (busy) return;
  busy = true;
  try { if (await work(e) !== false) say(t(done || 'Saved')); } catch (error) { say(error.message, true); } finally { busy = false; }
  await load().catch(error => say(error.message, true));
};
let busy = false, me, users, roles;
const enc = encodeURIComponent;
const nice = name => t(name.charAt(0).toUpperCase() + name.slice(1).replaceAll('_', ' '));
const isStaff = role => ![me.default, ...me.dynamic, 'user', 'guest', ...(set.customers || [])].includes(role);
const working = user => user.roles.filter(isStaff);
const whole = role => me.protected.includes(role.name);
const has = (role, area) => whole(role) || role.permissions.some(p => ['*', area].includes(p.object) && ['*', 'manage'].includes(p.action));
const leave = async user => { for (const role of working(user)) await api('DELETE', `/users/${enc(user.id)}/roles/${enc(role)}`); };

const person = user => {
  const own = working(user), self = user.id === me.user.id, change = me.root && !self;
  return h('tr', {}, h('td', {}, h('b', {}, user.username || '–'), self && h('small', {}, t('You'))), h('td', {}, user.email),
    h('td', {}, h('div', { className: 'tags' }, own.map(role => h('span', { className: 'tag' }, nice(role), change && h('button', { type: 'button', ariaLabel: t('Take away') + ' ' + nice(role), onclick: run(() => api('DELETE', `/users/${enc(user.id)}/roles/${enc(role)}`)) }, '✕'))),
      change && h('select', { ariaLabel: t('Add a role'), onchange: run(e => give(user.id, e.target.value)) }, h('option', { value: '' }, t('Add a role')), roles.filter(r => !own.includes(r.name)).map(r => h('option', { value: r.name }, nice(r.name)))))),
    h('td', {}, change && h('div', { className: 'tags' }, h('button', { type: 'button', onclick: run(() => confirm(t('{name} becomes a normal customer. The account stays.', { name: user.email })) && leave(user)) }, t('Remove from the staff')),
      h('button', { type: 'button', className: 'bad', onclick: run(async () => {
        if (!confirm(t('Delete the account {name}? This cannot be undone.', { name: user.email }))) return false;
        await leave(user);
        await api('DELETE', '/users/' + enc(user.id));
      }, 'Deleted') }, t('Delete the account')))));
};
const give = async (id, role) => {
  if (!role || me.protected.includes(role) && !confirm(t('This person can then do everything. Go on?'))) return false;
  await api('POST', `/users/${enc(id)}/roles`, { role });
};
const line = role => {
  const people = users.filter(u => u.roles.includes(role.name)).length, fixed = whole(role);
  return h('tr', {}, h('td', {}, h('b', {}, nice(role.name)), h('small', {}, t(role.description || ''))),
    set.areas.map(area => h('td', {}, h('input', { type: 'checkbox', checked: has(role, area.Name), disabled: fixed || !me.root, ariaLabel: nice(role.name) + ': ' + t(area.Text), onchange: run(e => api(e.target.checked ? 'POST' : 'DELETE', '/policies', { subject: role.name, object: area.Name, action: 'manage' })) }))),
    h('td', {}, people), h('td', {}, me.root && !fixed && h('button', { type: 'button', className: 'bad', onclick: run(() => confirm(t('Delete the role {name}? {n} people have it.', { name: nice(role.name), n: people })) && api('DELETE', '/roles/' + enc(role.name)), 'Deleted') }, t('Delete'))));
};
// load: reads everything again. shortcut: auth-perm sends all accounts, add a filter there above 10,000 accounts.
async function load() {
  me = await api('GET', '/me');
  if (set.view) me.root = false; // looks as another role
  const [u, r] = await Promise.all([api('GET', '/users'), api('GET', '/roles')]);
  const rank = role => { const at = me.protected.indexOf(role.name); return at < 0 ? me.protected.length : at; };
  users = u.users.map(user => ({ ...user, roles: user.roles || [] }));
  roles = r.roles.filter(role => isStaff(role.name)).map(role => ({ ...role, permissions: role.permissions || [] })).sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
  for (const e of document.querySelectorAll('[data-root]')) e.hidden = !me.root;
  $('only').hidden = me.root;
  $('people').replaceChildren(...users.filter(user => working(user).length).map(person));
  $('roles').tHead.replaceChildren(h('tr', {}, h('th', {}, t('Role')), set.areas.map(area => h('th', {}, t(area.Text))), h('th', {}, t('People')), h('th', {})));
  $('roles').tBodies[0].replaceChildren(...roles.map(line));
  const choose = $('add').elements.role, old = choose.value;
  choose.replaceChildren(h('option', { value: '' }, ''), ...roles.map(role => h('option', { value: role.name }, nice(role.name))));
  choose.value = old;
}
const fresh = on => { for (const e of document.querySelectorAll('[data-new]')) { e.hidden = !on; e.querySelector('input').required = on; } };
$('add').elements.email.addEventListener('input', () => fresh(false));
$('add').addEventListener('submit', run(async e => {
  const form = e.target, { email, role, username, password } = Object.fromEntries(new FormData(form)), found = users.find(u => u.email.toLowerCase() === email.trim().toLowerCase());
  if (found) { if (await give(found.id, role) === false) return false; } else if (!username.trim() || !password) {
    fresh(true); form.elements.username.focus();
    say(t('Nobody has this email yet. Write a name and a first password to make the account.'));
    return false;
  } else {
    if (me.protected.includes(role) && !confirm(t('This person can then do everything. Go on?'))) return false;
    await api('POST', '/users', { email: email.trim(), username: username.trim(), password, roles: [role] });
  }
  form.reset(); fresh(false);
}, 'Added'));
$('role').addEventListener('submit', run(async e => {
  const { name, description } = Object.fromEntries(new FormData(e.target)), key = name.trim().toLowerCase().replace(/\s+/g, '_');
  if ([...me.builtin, ...(set.customers || [])].includes(key) || roles.some(role => role.name === key)) throw new Error(t('This name is taken'));
  await api('POST', '/roles', { name: key, description: description.trim(), permissions: [] });
  e.target.reset();
}, 'Saved. Now tick what this role can do.'));
load().catch(error => say(error.message, true));
