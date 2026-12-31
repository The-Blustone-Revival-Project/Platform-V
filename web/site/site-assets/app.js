// SPDX-License-Identifier: GPL-3.0-only
// Page wording lives in each independent HTML document. Shared behavior inserts
// account data and selects local runtime messages; it never translates markup.
(function () {
  'use strict';
  // Resolve static configuration beside the site, including prefixed CDN releases.
  // API and OAuth routes intentionally remain at their same-origin root.
  const publicConfigUrl = new URL('../config.json', document.currentScript.src);
  const $ = id => document.getElementById(id);
  const locale = ['en','ko','ja','zh-CN','zh-TW'].includes(document.documentElement.lang) ? document.documentElement.lang : 'en';
  const messages = $('page-messages').content;
  let config, me, completionPayload, exportTicket;
  function hasMessage(key) { return !!messages.querySelector('[data-message="'+key+'"]'); }
  function m(key, values) {
    const node = messages.querySelector('[data-message="'+key+'"]');
    const text = node ? node.textContent : messages.querySelector('[data-message="generic_error"]').textContent;
    return text.replace(/\{([a-z_]+)\}/g, (_, name) => values && values[name] !== undefined ? String(values[name]) : '');
  }
  // World names and hunter references come from independent servers.
  // Build text nodes only and keep a world's records on this private page.
  function renderRecords(records) {
    const panel = $('records');
    if (!panel) return;
    panel.hidden = !records.length;
    if (panel.hidden) return;
    const world = $('record-world'), run = $('record-run'), data = $('record-data');
    const labels = {};
    $('record-labels').content.querySelectorAll('span').forEach(el => { labels[el.dataset.key] = el.textContent; });
    world.replaceChildren();
    records.forEach((r, i) => world.add(new Option((me.world_names || {})[r.server_id] || r.name, i)));
    function draw() {
      const record = records[world.selectedIndex], snapshot = record.snapshot;
      const totals = snapshot[run.value], c = totals.counts || {}, names = snapshot.hunter_names || {};
      const hunters = Object.keys(totals.hunters || {});
      data.replaceChildren();
      function add(tag, text, parent = data) {
        const el = document.createElement(tag);
        el.textContent = text; parent.appendChild(el); return el;
      }
      const lifetime = run.value === 'lifetime';
      const top = lifetime ? record.top || {} : {};
      function row(key, value, parent = data, metric = key) {
        const pct = metric && top[metric];
        const leaders = metric && lifetime && record.leaders && record.leaders[metric];
        const ranked = Number.isInteger(pct) && pct > 0 && pct < 100;
        const interactive = ranked || (leaders && leaders.length);
        const line = add(interactive ? 'button' : 'div', '', parent);
        line.className = metric === 'ratio' ? 'record-line record-ratio' : 'record-line';
        const label = labels[key] || key;
        add('span', label, line);
        const result = add('span', '', line);
        result.className = 'record-result';
        add('strong', value, result);
        if (interactive) {
          const tier = !ranked ? '' : pct === 1 ? 'gold' : pct <= 5 ? 'silver' : pct <= 10 ? 'bronze' : '';
          const medal = {gold:'🥇', silver:'🥈', bronze:'🥉'}[tier] || '🏅';
          const text = ranked ? labels.top.replace('{n}', number(pct)) : '';
          const badge = add('span', medal, result);
          badge.className = 'rank-badge ' + tier;
          badge.setAttribute('aria-hidden', 'true');
          line.type = 'button';
          line.setAttribute('aria-expanded', 'false');
          line.setAttribute('aria-label', [label, value, text, labels.leaders].filter(Boolean).join(' · '));
          const panel = add('div', '', parent);
          panel.className = 'record-leaders';
          panel.hidden = true;
          line.onclick = () => {
            panel.hidden = !panel.hidden;
            line.setAttribute('aria-expanded', String(!panel.hidden));
            if (panel.childElementCount) return;
            add('strong', [labels.leaders, text].filter(Boolean).join(' · '), panel);
            if (!leaders || !leaders.length) add('p', labels.noLeaders, panel);
            else leaders.forEach(entry => {
              const player = add('div', '#' + number(entry.place) + '  ' + entry.name, panel);
              const showAmount = metric === 'invites_held' ||
                (entry.place === 1 && (metric.endsWith('_wealth') || invitationMetrics.includes(metric)));
              if (showAmount && Number.isSafeInteger(entry.amount))
                add('strong', number(entry.amount), player);
            });
          };
        }
        return line;
      }
      if (record.honor) row('resets', number(snapshot.resets)).classList.add('honor');
      if (lifetime && record.ranked_on) {
        const ranked = new Date(record.ranked_on + 'T00:00:00Z').toLocaleDateString(locale, {timeZone:'UTC'});
        add('p', labels.ranked.replace('{date}', ranked), data).className = 'fine rank-date';
      }
      ['days','longest','highest_stage','dispatches','mirage_depth'].forEach(k => row(k, number(c[k] || 0)));
      const invitationMetrics = ['invites_held','invites_week_used','invites_best_week'];
      row('hunters', number(hunters.length));
      for (const mode of ['club','blitz']) {
        add('h3', labels[mode]);
        if (mode === 'club') {
          for (const key of invitationMetrics) row(key, c[key] == null ? '—' : number(c[key]));
          const best = totals.club_best;
          row('club_best', best ? '#' + number(best.rank) : '—');
          if (best) {
            const card = add('div', '');
            card.className = 'club-record';
            const day = new Date(best.date + 'T00:00:00Z').toLocaleDateString(locale, {timeZone:'UTC'});
            add('div', day + ' UTC · ' + labels.teamPower + ' ' + number(best.team.power), card);
            const team = add('div', '', card);
            team.className = 'club-team';
            team.setAttribute('role', 'group');
            team.setAttribute('aria-label', labels.attackTeam);
            for (const ref of best.team.refs) {
              // Awakened variants share their base hunter's portrait.
              const match = /^([0-9]{3})(?:_[0-9]+)?$/.exec(ref);
              if (!match) continue;
              const face = add('img', '', team);
              face.alt = names[ref] || '';
              face.onerror = () => face.remove();
              face.src = new URL('site-assets/hunters/C' + match[1] + '.png', publicConfigUrl);
            }
          }
        }
        for (const side of ['attack','defense']) {
          for (const outcome of ['wins','losses']) {
            const key = mode + '_' + side + '_' + outcome;
            const pending = mode === 'blitz' && side === 'defense' && c[key] == null;
            row(labels[side] + ' · ' + labels[outcome], pending ? '—' : number(c[key] || 0), data, key);
          }
        }
        if (mode === 'club' || c.blitz_defense_wins == null)
          add('p', labels[mode + 'Note']).className = 'fine';
      }
      add('h3', labels.chat);
      if (lifetime) {
        ['Social', 'Guild', 'Days', 'Best'].forEach(k => row('chat' + k, number((record.chat || {})[k] || 0), data, null));
      }
      ['support_requested','support_provided'].forEach(k => row(k, number(c[k] || 0), data, null));
      add('h3', labels.money);
      ['fuel','rupees','helium','invites','manda'].forEach(k => {
        for (const direction of ['received','used','wealth']) {
          const metric = k + '_' + direction;
          const value = direction === 'wealth' ? (c[k+'_received'] || 0) - (c[k+'_used'] || 0) : c[metric] || 0;
          row((k === 'manda' ? labels.freeManda : labels[k]) + ' · ' + labels[direction], number(value), data, metric);
        }
      });
      add('h3', labels.pulls);
      const recruits = Object.keys(c).filter(k => k.startsWith('pull_')).reduce((sum,k) => sum+c[k], 0);
      const stars = [1,2,3,4];
      if (c.recruit_rank_5) stars.push(5);
      const recruited = stars.map(n => c['recruit_rank_'+n] || 0);
      row('acquired', number(recruits), data, 'recruits');
      breakdown(labels.rarity, stars.map(n => n+'★'), [[labels.acquired, recruited]]);
      row('ratio', c.random ? number(c.rare || 0) + '/' + number(c.random) + ' (' +
        new Intl.NumberFormat(locale, {style:'percent',maximumFractionDigits:1}).format((c.rare || 0)/c.random) + ')' : '—');
      add('p', labels.ratioNote).className = 'fine';
      add('h3', labels.gems);
      // Existing saves have source totals only. Never infer rarity from a purchase.
      const legacy = (c.gem_daily || 0) + (c.gem_manda || 0) + (c.gem_mileage || 0);
      const ranks = [1,2,3,4,5].map(n => c['gem_rank_' + n] || 0);
      row('acquired', number(legacy + ranks.reduce((a,b) => a+b, 0)), data, null);
      function breakdown(title, headers, rows) {
        const table = add('table', '');
        table.className = 'jewel-stats';
        const header = table.createTHead().insertRow();
        [title, ...headers].forEach(text => { add('th', text, header).scope = 'col'; });
        const body = table.createTBody();
        rows.forEach(([name, values]) => {
          const tr = body.insertRow();
          add('th', name, tr).scope = 'row';
          values.forEach(value => add('td', number(value), tr));
        });
      }
      breakdown(labels.rarity, ranks.map((_,i) => (i+1)+'★'), [[labels.acquired, ranks]]);
    }
    world.onchange = run.onchange = draw;
    draw();
  }
  function status(text, bad) {
    if ($('status')) { $('status').textContent = text; $('status').classList.toggle('error', !!bad); }
  }
  const date = value => value ? new Date(value).toLocaleDateString(locale,{year:'numeric',month:'short',day:'numeric'}) : m('missing_date');
  const number = value => new Intl.NumberFormat(locale).format(value);
  function relative(seconds) {
    const n = Math.max(0, seconds || 0);
    for (const [unit,size] of [['days',86400],['hours',3600],['minutes',60]]) {
      if (n >= size) {
        const count = Math.floor(n/size);
        const key = 'relative_'+unit+(count===1 && hasMessage('relative_'+unit+'_one') ? '_one' : '');
        return m(key,{n:number(count)});
      }
    }
    return m('relative_now');
  }
  async function api(path, body) {
    const options = {credentials:'same-origin',cache:'no-store',headers:{'X-Page-Language':locale}};
    if (body !== undefined) {
      options.method='POST'; options.headers['Content-Type']='application/json'; options.body=JSON.stringify(body);
      if (me) options.headers['X-CSRF-Token']=me.csrf_token;
    }
    const response = await fetch(config.apiBase+path,options);
    if (!response.ok) {
      let code='service_unavailable';
      try { code=(await response.json()).error||code; } catch (_) {}
      const error = new Error(m(hasMessage(code) ? code : 'generic_error'));
      error.code = code;
      throw error;
    }
    return response.json();
  }
  const failure = error => error instanceof TypeError || error instanceof SyntaxError ? m("service_unavailable") : error.message;
  function wire(id, fn) {
    if (!$(id)) return;
    $(id).addEventListener('click',async function () {
      this.disabled=true;
      try { await fn(); } catch (e) { status(failure(e),true); } finally { this.disabled=false; }
    });
  }
  function gameBridgeAvailable() {
    const bridge=window.VSWebViewBridge;
    return !!bridge && typeof bridge.SetData==='function' && typeof bridge.CloseView==='function';
  }
  function closeBridge(payload) {
    const bridge=window.VSWebViewBridge;
    if (!gameBridgeAvailable()) {
      status(m('bridge_manual')); return false;
    }
    // Credentials are used only in this one-use, in-memory native completion.
    // Never put them in URLs, browser storage, page text, analytics or console.
    bridge.SetData(JSON.stringify(payload)); bridge.CloseView(); return true;
  }
  function setupAccountSwitch() {
    if (!$('game-switch') || !gameBridgeAvailable()) return;
    $('game-switch').hidden=false;
    $('switch-guest').hidden=!!me.discord_linked;
    $('switch-linked').hidden=!me.discord_linked;
    function show(open) {
      $('switch-panel').hidden=!open;
      $('switch-account').setAttribute('aria-expanded',String(open));
      $('switch-error').hidden=true;
      if (!open) $('switch-account').focus();
    }
    wire('switch-account',()=>show($('switch-panel').hidden));
    wire('cancel-switch',()=>show(false));
    wire('confirm-switch',async ()=>{
      $('switch-account').disabled=$('cancel-switch').disabled=true;
      $('switch-error').hidden=true;
      try {
        if (!gameBridgeAvailable()) throw new Error(m('bridge_manual'));
        const result=await api('/logout',{});
        if (!result.signed_out) throw new Error(m('generic_error'));
        $('account-content').hidden=true;
        status(m('web_closed'));
        closeBridge({result_code:1,action_type:7,ret_data:{}});
      } catch (error) {
        if ($('account-content').hidden) throw error;
        $('switch-error').textContent=failure(error);
        $('switch-error').hidden=false;
      } finally {
        $('switch-account').disabled=$('cancel-switch').disabled=false;
      }
    });
  }
  async function loadMe() { me=await api('/me'); return me; }
  function setupFlag() {
    if (!$('flag-panel') || !Array.isArray(me.supported_country_codes)) return;
    const panel=$('flag-panel'), edit=$('flag-edit'), picker=$('flag-picker');
    const search=$('flag-search'), select=$('flag-select'), review=$('flag-review');
    const save=$('flag-save'), cancel=$('flag-cancel'), notice=$('flag-status');
    // The localized page supplies names, PV supplies the selectable codes.
    const names = new Map(Array.from(select.options, o => [o.value, o.text]));
    const codes = Array.from(names.keys()).filter(code => me.supported_country_codes.includes(code));
    function label(code) {
      if (!code) return '🌐 ' + m('flag_neutral');
      const flag = Array.from(code, c => String.fromCodePoint(127397 + c.charCodeAt(0))).join('');
      return flag + ' ' + (names.get(code) || code);
    }
    function render() {
      panel.hidden=false;
      $('flag-current').textContent=label(me.country_code);
      edit.hidden=me.country_changes_remaining !== 1;
      edit.textContent=m(me.country_code ? 'flag_edit' : 'flag_choose');
      $('flag-left').textContent=edit.hidden ? m('flag_locked') : me.country_code ? m('flag_left') : '';
      edit.setAttribute('aria-expanded','false');
      picker.hidden=true;
    }
    function filter() {
      const q=search.value.trim().toLowerCase();
      const matches=codes.filter(c => c!==me.country_code && names.get(c).toLowerCase().includes(q));
      select.options.length=0;
      select.add(new Option(m(matches.length ? 'flag_select' : 'flag_none'),''));
      matches.forEach(code => select.add(new Option(label(code),code)));
      if (matches.length===1) select.selectedIndex=1;
      review.disabled=!select.value;
    }
    let pending;
    edit.onclick=() => {
      if (!picker.hidden) { cancel.click(); return; }
      edit.setAttribute('aria-expanded','true');
      notice.textContent=search.value='';
      picker.hidden=$('flag-fields').hidden=review.hidden=false;
      $('flag-preview').hidden=save.hidden=true;
      filter();
      search.focus();
    };
    search.oninput=filter;
    select.onchange=() => { review.disabled=!select.value; };
    cancel.onclick=() => { pending=null; render(); edit.focus(); };
    review.onclick=() => {
      if (!select.value) return;
      pending={country_code:select.value, expected_country_code:me.country_code};
      $('flag-change').textContent=label(me.country_code)+' → '+label(select.value);
      $('flag-warning').textContent=m(me.country_code ? 'flag_last' : 'flag_first');
      save.textContent=m(me.country_code ? 'flag_confirm' : 'flag_set');
      $('flag-fields').hidden=review.hidden=true;
      $('flag-preview').hidden=save.hidden=false;
      cancel.focus();
    };
    save.onclick=async () => {
      if (!pending || save.disabled) return;
      save.disabled=cancel.disabled=edit.disabled=true;
      try {
        const result=await api('/country',pending);
        me.country_code=result.country_code;
        me.country_changes_remaining=result.country_changes_remaining;
        render();
        notice.textContent=m('flag_saved');
      } catch (error) {
        // Never submit a second choice against a stale or uncertain state.
        picker.hidden=edit.hidden=true;
        edit.setAttribute('aria-expanded','false');
        notice.textContent=['country_changed','country_change_used'].includes(error.code)
          ? m('flag_stale') : failure(error);
      } finally {
        pending=null;
        save.disabled=cancel.disabled=edit.disabled=false;
      }
    };
    render();
  }
  function showAccount() {
    const s=me.statistics;
    $('account-content').hidden=false; status('');
    $('display-name').textContent=me.display_name;
    $('pvid').textContent=String(me.pvid);
    $('account-kind').textContent=m(me.discord_linked ? 'kind_linked' : 'kind_guest');
    $('link-card').hidden=me.discord_linked;
    if ($('combined-export')) $('combined-export').hidden=!me.discord_linked;
    if ($('quick-link')) $('quick-link').hidden=me.discord_linked;
    if (me.profile_url) {
      const photo=new URL(me.profile_url,location.origin);
      const profileOrigin=me.profile_origin || location.origin;
      if ((photo.origin===location.origin || (photo.protocol==='https:' && photo.origin===profileOrigin)) && photo.pathname.startsWith('/profiles/')) {
        $('avatar').src=photo.href; $('avatar').hidden=false; $('avatar-fallback').hidden=true;
      }
    }
    $('account-age').textContent=number(s.account_age_days);
    $('joined-date').textContent=m('joined',{date:date(s.joined_at)});
    $('days-adventuring').textContent=number(s.days_adventuring);
    $('world-count').textContent=number(s.worlds_visited);
    $('like-count').textContent=number(s.like_count || 0);
    renderRecords(s.records || []);
    $('world-timeline').replaceChildren();
    s.world_timeline.forEach(v => {
      const li=document.createElement('li');
      li.textContent=(me.world_names && me.world_names[v.server_id]) || m('world',{id:v.server_id});
      const small=document.createElement('small'); small.textContent=m('first_visit',{date:date(v.first_at)});
      li.appendChild(small); $('world-timeline').appendChild(li);
    });
    if (!s.world_timeline.length) {
      const li=document.createElement('li'); li.textContent=m('no_worlds'); $('world-timeline').appendChild(li);
    }
    $('history-note').textContent=m(s.world_history_since_creation ? 'history_complete' : 'history_incomplete');
    $('welcome-heading').textContent=m(s.previous_login_at ? 'welcome_back' : 'welcome_first');
    $('previous-login').textContent=s.previous_login_at ? m('previous_login',{relative:relative(s.seconds_since_previous_login),date:date(s.previous_login_at)}) : m('beginning');
    $('discord-anniversary').textContent=s.discord_linked_at ? m('discord_anniversary',{date:date(s.discord_linked_at),n:number(s.discord_linked_days)}) : m('unlinked_note');
    $('tracking-note').textContent=s.tracking_since ? m('tracking_note',{date:date(s.tracking_since)}) : m('tracking_pending');
  }
  async function init() {
    const response=await fetch(publicConfigUrl,{cache:'no-store'});
    if (!response.ok) throw new Error(m('config_error'));
    config=await response.json();
    if (config.apiBase!=='/web-api') throw new Error(m('routing_error'));
    const page=document.body.dataset.page;
    // Optional account origin keeps My Info/support on a separate host from login.
    if (config.accountOrigin && ['login','complete'].includes(page)) {
      const account=new URL(config.accountOrigin);
      if (account.protocol!=='https:' || account.username || account.password || account.pathname!=='/' || account.search || account.hash) throw new Error(m('routing_error'));
      document.querySelectorAll('a[href]').forEach(a => {
        const target=new URL(a.getAttribute('href'),location.href);
        if (target.origin===location.origin && /\/(?:support|account)\.html$/.test(target.pathname)) a.href=account.origin+target.pathname;
      });
    }
    wire('discord-login',() => { location.assign('/oauth/discord/start?lang='+encodeURIComponent(locale)); });
    if (page==='account') {
      await loadMe(); showAccount(); setupFlag(); setupAccountSwitch();
      const restrict=() => {
        ['flag-edit','flag-picker','quick-link','link-card','combined-export','prepare-export','show-delete','delete-panel']
          .forEach(id => { if ($(id)) $(id).hidden=true; });
        status(m('fresh_login_required'));
      };
      if (me.read_only) restrict();
      else if (me.elevated_until) setTimeout(restrict,Math.max(0,Date.parse(me.elevated_until)-Date.now()));
      if ($('deletion-policy')) {
        const seconds=me.deletion_grace_seconds;
        if (!seconds) $('show-delete').hidden=true;
        else {
          const scale=seconds%86400===0 ? 86400 : seconds%3600===0 ? 3600 : 60;
          const unit=scale===86400 ? 'days' : scale===3600 ? 'hours' : 'minutes';
          const key='grace_'+unit;
          $('deletion-policy').textContent=$('deletion-policy').textContent.replace('{duration}',m(key,{n:number(seconds/scale)}));
        }
      }
      // Both buttons use the same authenticated request and in-flight guard.
      if ($('quick-link')) $('quick-link').addEventListener('click', () => $('link-discord').click());
      wire('link-discord',async () => {
        const result=await api('/link',{}); const next=new URL(result.authorize_url,location.origin);
        if (next.origin!==(result.authorize_origin || location.origin) || next.protocol!=='https:' && next.origin!==location.origin) throw new Error(m('authorization_error'));
        location.assign(next.href);
      });
      async function prepareExport(selection) {
        const result=await api('/export',selection); const link=new URL(result.download_url,location.origin);
        if (link.origin!==location.origin) throw new Error(m('export_destination_error'));
        $('export-ready').hidden=false; $('export-link').href=link.href; $('export-url').value=link.href;
        status(m('export_ready'));
      }
      wire('prepare-export',() => prepareExport({}));
      wire('retrieve-export',async () => {
        const input=$('export-code');
        if (!input.reportValidity()) return;
        await prepareExport({request_id:input.value.trim()});
        input.value='';
      });
      wire('copy-export',async () => {
        if (navigator.clipboard) { await navigator.clipboard.writeText($('export-url').value); status(m('link_copied')); }
        else { $('export-url').select(); status(m('link_copy_manual')); }
      });
      wire('show-delete',() => { $('delete-panel').hidden=false; $('confirm-pvid').focus(); });
      wire('cancel-delete',() => { $('delete-panel').hidden=true; $('confirm-pvid').value=''; status(''); });
      wire('confirm-delete',async () => {
        if ($('confirm-pvid').value!==String(me.pvid)) throw new Error(m('confirm_error'));
        const receipt=await api('/delete',{confirm_pvid:me.pvid});
        $('account-content').hidden=true;
        status('');
        $('deadline').textContent=m('scheduled',{date:new Date(receipt.delete_at).toLocaleString(locale)});
        $('discord-cancel').hidden=!!receipt.cancel_code;
        $('guest-code').hidden=!receipt.cancel_code;
        $('recovery-code').value=receipt.cancel_code || '';
        $('deletion-receipt').hidden=false;
        $('deletion-receipt').scrollIntoView();
      });
      wire('leave-account',() => {
        $('recovery-code').value='';
        closeBridge({result_code:1,action_type:7,ret_data:{}});
      });
      wire('sign-out',async () => { await api('/logout',{}); $('account-content').hidden=true; status(m('web_closed')); });
    }
    if (page==='complete') {
      const reason=location.hash.slice(1); history.replaceState(null,'',location.pathname);
      if (['unavailable','expired','cancelled'].includes(reason)) {
        $('completion-heading').textContent=m(reason==='cancelled' ? 'completion_cancelled_title' : 'completion_error_title');
        $('completion-message').textContent=m(reason==='cancelled' ? 'completion_cancelled_message' : 'completion_error_message');
        status(''); completionPayload={result_code:1,action_type:0,ret_data:{}};
      } else {
        await loadMe(); completionPayload=await api('/complete',{});
        if (reason==='linked' && completionPayload.result_code===1 && completionPayload.action_type===0) {
          $('completion-heading').textContent=m('link_complete');
          $('completion-message').textContent=m('link_safe');
          $('completion-ready').hidden=true;
          $('linked-instructions').hidden=false;
          status('');
        } else {
          status(m('login_complete'));
        }
      }
      $('return-game').disabled=false;
      wire('return-game',() => { if (closeBridge(completionPayload)) completionPayload=null; });
    }
    if (page==='export') {
      exportTicket=location.hash.slice(1); history.replaceState(null,'',location.pathname);
      if (!/^[A-Za-z0-9_-]{43}$/.test(exportTicket)) {
        $('download-export').disabled=true; throw new Error(m('export_open_link'));
      }
      wire('download-export',async () => {
        const response=await fetch(config.apiBase+'/export/redeem',{method:'POST',credentials:'omit',cache:'no-store',headers:{'Content-Type':'application/json'},body:JSON.stringify({ticket:exportTicket})});
        if (!response.ok) throw new Error(m(response.status===410 ? 'export_expired' : 'export_failed'));
        const blob=await response.blob(); const href=URL.createObjectURL(blob); const a=document.createElement('a');
        a.href=href; a.download='Blustone-Export.zip'; a.click(); setTimeout(() => URL.revokeObjectURL(href),60000);
        exportTicket=''; status(m('export_downloaded')); $('download-export').hidden=true;
      });
    }
    if (page==='support') {
      wire('recover-guest',async () => {
        const input=$('cancel-code'), result=$('recover-result');
        try {
          await api('/cancel-deletion',{code:input.value.trim()});
          input.value='';
          result.textContent=m('cancelled_deletion');
        } catch (e) {
          result.textContent=e.code==='invalid_request' ? m('cancellation_unavailable') : failure(e);
        }
      });
      const response=await fetch(config.apiBase+'/support',{credentials:'omit',cache:'no-store'});
      if (response.ok) {
        const info=await response.json(); const target=new URL(info.support_contact);
        if (['https:','mailto:'].includes(target.protocol)) { $('support-link').href=target.href; $('support-link').textContent=m('support_contact_label'); }
      } else { status(m('support_unavailable')); }
    }
  }
  init().catch(e => status(failure(e),true));
}());
