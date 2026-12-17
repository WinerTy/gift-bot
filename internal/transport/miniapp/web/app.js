'use strict';

const app = document.querySelector('#app');
const nav = document.querySelector('.bottom');
const notice = document.querySelector('#notice');
const webApp = window.Telegram?.WebApp;
const launchParams = new URLSearchParams(window.location.hash.slice(1));
// The SDK may be unavailable; forward the original launch data for server-side signature validation.
const initData = webApp?.initData || launchParams.get('tgWebAppData') || '';
let profile = null;
let scope = 'my';
let currentWish = null;
let currentSaving = null;
let pageVersion = 0;
let photoURLs = [];
let busy = false;
let noticeTimer;
const labels = {my:'Мои желания', partner:'Желания партнёра', shared:'Для нас двоих'};
const visibility = {public:'Видно партнёру', private:'Только мне', shared:'Для нас двоих'};
const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
const rubles = value => new Intl.NumberFormat('ru-RU', {style:'currency', currency:'RUB', maximumFractionDigits:2}).format(value / 100);

function amount(value, optional = false) {
 if (optional && value.trim() === '') return null;
 if (!/^\d{1,9}([.,]\d{1,2})?$/.test(value.trim())) throw new Error('Введите сумму в рублях, не больше двух знаков после запятой.');
 const [whole, fraction = ''] = value.trim().replace(',', '.').split('.');
 const result = Number(whole) * 100 + Number(fraction.padEnd(2, '0'));
 if (result > 10000000000) throw new Error('Максимальная сумма — 100 000 000 ₽.');
 return result;
}

async function request(path, {method = 'GET', body, photo = false} = {}) {
 const controller = new AbortController();
 const timer = setTimeout(() => controller.abort(), 45000);
 try {
  const headers = {Authorization: 'tma ' + initData};
  if (body !== undefined && !photo) headers['Content-Type'] = 'application/json';
  const response = await fetch('/api' + path, {method, headers, body:body === undefined ? undefined : photo ? body : JSON.stringify(body), signal:controller.signal, cache:'no-store'});
  if (!response.ok) {
   let data; try { data = await response.json(); } catch { /* Proxy may return a non-JSON error. */ }
   throw new Error(data?.error || `Сервер недоступен (${response.status}). Повторите позже.`);
  }
  return photo && method === 'GET' ? response.blob() : response.json();
 } catch (error) {
  if (error.name === 'AbortError') throw new Error('Сервер не ответил вовремя. Проверьте результат перед повтором.');
  if (error instanceof TypeError) throw new Error('Нет соединения. Проверьте интернет и повторите.');
  throw error;
 } finally { clearTimeout(timer); }
}

function notify(text, error = false) {
 clearTimeout(noticeTimer); notice.textContent = text; notice.dataset.error = String(error); notice.hidden = false;
 noticeTimer = setTimeout(() => { notice.hidden = true; }, error ? 12000 : 5000);
}
function replacePage(html, active = scope) {
 pageVersion++;
 photoURLs.forEach(URL.revokeObjectURL); photoURLs = [];
 app.innerHTML = html; app.setAttribute('aria-busy', 'false');
 nav.hidden = !profile;
 nav.querySelectorAll('button').forEach(button => {
  const selected = button.dataset.scope === active || (active === 'savings' && button.dataset.action === 'savings');
  if (selected) button.setAttribute('aria-current', 'page'); else button.removeAttribute('aria-current');
 });
 window.scrollTo(0, 0);
 return pageVersion;
}
function backButton() { return '<button class="back" data-action="list">‹ К списку</button>'; }
function confirmAction(title, text) {
 const dialog = document.querySelector('#confirm');
 document.querySelector('#confirm-title').textContent = title;
 document.querySelector('#confirm-text').textContent = text;
 dialog.returnValue = '';
 return new Promise(resolve => { dialog.addEventListener('close', () => resolve(dialog.returnValue === 'ok'), {once:true}); dialog.showModal(); });
}

async function showList(nextScope = scope) {
 const items = await request('/wishes?scope=' + encodeURIComponent(nextScope));
 scope = nextScope;
 const intro = scope === 'my' ? 'Идеи, которые хочется сохранить. Чтобы однажды они стали подарками.' : scope === 'partner' ? 'Выберите подарок. Бронь и личная копилка останутся сюрпризом.' : 'Совместные планы, большие и маленькие.';
 replacePage(`<section class="intro"><h1>${labels[scope]}</h1><p class="muted">${intro}</p><button class="primary" data-action="create">＋ Добавить желание</button></section>
  ${items.length ? `<div class="list">${items.map(item => `<button class="wish-row" data-action="wish" data-id="${item.id}"><span class="wish-icon" aria-hidden="true">${item.priority ? '★' : '✳'}</span><span class="wish-copy"><strong>${esc(item.title)}</strong><small>${esc(item.price === null ? 'Цена не указана' : rubles(item.price))}${item.photos ? ' · Фото: ' + item.photos : ''}${item.reserved_by_me ? ' · Ваша бронь' : item.reserved ? ' · Уже забронировано' : ''}</small></span><span class="row-end" aria-hidden="true">›</span></button>`).join('')}</div>` : `<section class="empty"><h2>Здесь пока нет желаний</h2><p>${scope === 'partner' ? 'Когда партнёр сохранит публичное желание, оно появится здесь.' : 'Добавьте первую идею — достаточно названия.'}</p></section>`}`);
}

async function loadPhotos(item, version) {
 const images = app.querySelectorAll('[data-photo-index]');
 for (const image of images) {
  if (version !== pageVersion) return;
  try {
   const blob = await request(`/wishes/${item.id}/photos/${image.dataset.photoIndex}`, {photo:true});
   if (version !== pageVersion) return;
   const url = URL.createObjectURL(blob); photoURLs.push(url); image.src = url;
  } catch { if (version === pageVersion) image.alt = 'Фото не загрузилось. Откройте подарок ещё раз.'; }
 }
}
async function showWish(id) {
 const data = await request('/wishes/' + id);
 currentWish = data.wish;
 const item = currentWish;
 const safeLinks = (item.links || []).filter(link => /^https?:\/\//i.test(link));
 const version = replacePage(`${backButton()}<div><span class="tag">${esc(visibility[item.type])}</span>${item.priority ? '<span class="tag">★ В приоритете</span>' : ''}</div>
  <h1>${esc(item.title)}</h1><p class="price">${item.price === null ? 'Цена пока не указана' : esc(rubles(item.price))}</p>
  ${item.photos ? `<div class="gallery" aria-label="Фотографии подарка">${Array.from({length:item.photos}, (_,i) => `<figure><img data-photo-index="${i}" alt="Фото ${i+1}: ${esc(item.title)}"><figcaption>${i+1} из ${item.photos}</figcaption></figure>`).join('')}</div>` : ''}
  ${item.description ? `<p class="description">${esc(item.description)}</p>` : ''}
  ${safeLinks.length ? `<section class="details links"><h2>Где найти</h2>${safeLinks.map((link,i) => `<a href="${esc(link)}" target="_blank" rel="noopener noreferrer">${esc(new URL(link).hostname)}${safeLinks.length > 1 ? ' (' + (i+1) + ')' : ''}</a>`).join('')}</section>` : ''}
  ${item.reserved ? `<p class="tag">${item.reserved_by_me ? 'Вы забронировали этот подарок' : 'Этот подарок уже забронирован'}</p>` : ''}
  <div class="actions">
   ${item.can_edit ? '<button data-action="edit">Редактировать</button>' : ''}
   ${item.type === 'shared' ? `<button data-action="priority">${item.priority ? 'Убрать приоритет' : '★ Сейчас актуально'}</button>` : ''}
   ${item.type === 'public' && !item.is_owner && (!item.reserved || item.reserved_by_me) ? `<button data-action="${item.reserved_by_me ? 'unreserve' : 'reserve'}">${item.reserved_by_me ? 'Снять бронь' : 'Я подарю'}</button>` : ''}
  </div>
  ${data.saving && data.saving.status !== 'cancelled' ? `<section class="details"><h2>${data.saving.status === 'completed' ? 'Подарок куплен' : 'Копилка на этот подарок'}</h2><p>${esc(rubles(data.saving.saved))} из ${esc(rubles(data.saving.target))}</p><button data-action="saving" data-id="${data.saving.id}">Открыть копилку</button></section>` : ''}
  ${(item.type === 'shared' || (item.type === 'public' && !item.is_owner && (!item.reserved || item.reserved_by_me))) && (!data.saving || data.saving.status !== 'active') ? '<button class="primary wide" data-action="start-saving">Начать копить</button>' : ''}
  ${item.can_edit && item.photos ? '<div class="actions"><button class="danger" data-action="clear-photos">Удалить все фото</button></div>' : ''}
  ${item.is_owner ? '<div class="actions"><button class="danger" data-action="delete-wish">Удалить желание</button></div>' : ''}`);
 void loadPhotos(item, version);
}

function wishForm(item = null) {
 replacePage(`${backButton()}<h1>${item ? 'Детали подарка' : 'Что хочется?'}</h1><p class="muted">Обязательно только название. Остальное можно добавить позже.</p>
 <form id="wish-form" data-id="${item?.id || ''}" data-base-photos="${item?.photos || 0}" data-uploaded="0">
  <label>Название<input name="title" maxlength="128" required value="${esc(item?.title)}" placeholder="Например, плёночный фотоаппарат"></label>
  <label>Описание<textarea name="description" maxlength="2048" placeholder="Цвет, размер, важные детали">${esc(item?.description)}</textarea></label>
  <label>Цена, ₽<input name="price" inputmode="decimal" value="${item?.price == null ? '' : item.price / 100}" placeholder="Необязательно"></label>
  <label>Кто увидит<select name="type" ${item && !item.is_owner ? 'disabled' : ''}>${Object.entries(visibility).map(([value,label]) => `<option value="${value}" ${(item?.type || (scope === 'shared' ? 'shared' : 'public')) === value ? 'selected' : ''}>${label}</option>`).join('')}</select></label>
  <label>Ссылки<textarea name="links" placeholder="Каждая ссылка с новой строки">${esc(item?.links?.join('\n'))}</textarea></label>
  <label>Добавить фотографии<input name="photos" type="file" accept="image/jpeg,image/png" multiple><span class="hint">JPEG или PNG, до 5 МБ на фото. Всего до 10 фото${item?.photos ? ' (сейчас ' + item.photos + ')' : ''}. Новые фото добавятся к существующим.</span></label>
  <button class="primary" type="submit">Сохранить желание</button>
 </form>`);
}
async function saveWish(form) {
 const files = [...form.elements.photos.files];
 const uploaded = Number(form.dataset.uploaded);
 if (Number(form.dataset.basePhotos) + files.length > 10) throw new Error('Всего можно добавить до 10 фотографий.');
 for (const file of files) if (!['image/jpeg','image/png'].includes(file.type) || file.size > 5 * 1024 * 1024) throw new Error('Выберите JPEG или PNG до 5 МБ на фото.');
 const body = {title:form.elements.title.value, description:form.elements.description.value, price:amount(form.elements.price.value,true), type:form.elements.type.value, links:form.elements.links.value.split('\n').map(link => link.trim()).filter(Boolean)};
 const existing = form.dataset.id;
 const item = await request('/wishes' + (existing ? '/' + existing : ''), {method:existing ? 'PUT' : 'POST', body});
 // Retain the created ID and successful upload count on a partial failure, so retry cannot create another wish.
 form.dataset.id = item.id;
 for (let i = uploaded; i < files.length; i++) {
  try { await request(`/wishes/${item.id}/photos`, {method:'POST', body:files[i], photo:true}); form.dataset.uploaded = i + 1; }
  catch (error) { throw new Error('Желание сохранено. Не все фото добавлены: ' + error.message + ' Нажмите «Сохранить» для повтора оставшихся фото.'); }
 }
 await showWish(item.id); notify('Желание сохранено');
}

async function showSavings() {
 const items = await request('/savings');
 replacePage(`<section class="intro"><h1>Копилки</h1><p class="muted">Понемногу — к подаркам. Личные накопления видны только вам, общие — вам обоим.</p></section>
 ${items.length ? `<div class="list">${items.map(item => `<button class="wish-row" data-action="saving" data-id="${item.id}"><span class="wish-icon" aria-hidden="true">♡</span><span class="wish-copy"><strong>${esc(item.title)}</strong><small>${esc(rubles(item.saved))} из ${esc(rubles(item.target))}<br>${item.shared ? 'Копим вместе' : 'Только для вас'}</small></span><span class="row-end" aria-hidden="true">›</span></button>`).join('')}</div>` : '<section class="empty"><h2>На что будем копить?</h2><p>Откройте общее желание или подарок партнёра и нажмите «Начать копить».</p><button data-action="list" data-scope="shared">Выбрать общее желание</button></section>'}`, 'savings');
}
async function showSaving(id) {
 const item = await request('/savings/' + id); currentSaving = item;
 replacePage(`<button class="back" data-action="savings">‹ Все копилки</button><div><span class="tag">${item.shared ? 'Копим вместе' : 'Только для вас'}</span></div><h1>${esc(item.title)}</h1>
 <section class="details"><h2>${item.status === 'completed' ? 'Подарок куплен' : 'Уже отложено'}</h2><p class="price">${esc(rubles(item.saved))}</p><p class="muted">Цель — ${esc(rubles(item.target))}</p>${(item.contributions || []).length ? `<dl>${item.contributions.map(c => `<dt>${esc(c.name)}</dt><dd>${esc(rubles(c.amount))}</dd>`).join('')}</dl>` : ''}</section>
 ${item.status === 'active' ? `<form id="saving-form"><label>Сумма, ₽<input name="amount" inputmode="decimal" required placeholder="Например, 500"></label><div class="actions"><button class="primary" name="operation" value="deposit">Пополнить</button><button name="operation" value="withdraw">Снять</button><button name="operation" value="target">Изменить цель</button></div></form>
 <div class="actions"><button data-action="complete-saving">Подарок куплен</button><button class="danger" data-action="cancel-saving">Закрыть копилку</button></div>` : ''}
 <button class="wide" data-action="wish" data-id="${item.wish_id}">Открыть подарок</button>`, 'savings');
}
function startSavingForm() {
 replacePage(`${backButton()}<h1>Копим на подарок</h1><p>${esc(currentWish.title)}</p><form id="start-saving-form"><label>Цель, ₽<input name="target" inputmode="decimal" required value="${currentWish.price ? currentWish.price / 100 : ''}" placeholder="Сколько нужно накопить"></label><p class="hint">${currentWish.type === 'shared' ? 'Общая копилка будет видна вам обоим.' : 'Подарок забронируется за вами. Автор не увидит копилку.'}</p><button class="primary">Создать копилку</button></form>`);
}
function showProfile() {
 replacePage(`<h1>Ваш профиль</h1><dl><dt>Имя</dt><dd>${esc(profile.name)}</dd><dt>Telegram ID</dt><dd>${profile.telegram_id}</dd><dt>Пол</dt><dd>${esc({male:'Мужской',female:'Женский',unknown:'Не указан'}[profile.gender])}</dd></dl><p class="hint">Это тот же профиль, желания и копилки, что и в чате с ботом.</p><button data-action="list">Открыть желания</button>`, 'profile');
}
function registration() {
 replacePage('<section class="intro"><h1>Подарки начинаются с идеи</h1><p class="muted">Сохраняйте желания для себя и друг друга. Сначала создадим профиль.</p></section><form id="profile-form"><label>Пол<select name="gender"><option value="unknown">Не указывать</option><option value="male">Мужской</option><option value="female">Женский</option></select></label><button class="primary">Создать профиль</button></form>');
}

async function run(action) {
 if (busy) return;
 busy = true; document.body.classList.add('busy');
 const enabled = [...document.querySelectorAll('button,input,textarea,select')].filter(control => !control.disabled);
 // Keep form controls enabled for reading; block duplicate events with the busy flag.
 document.querySelectorAll('button:not(dialog button)').forEach(button => { button.disabled = true; });
 app.setAttribute('aria-busy','true');
 try { await action(); } catch (error) { notify(error.message, true); }
 finally { busy = false; document.body.classList.remove('busy'); app.setAttribute('aria-busy','false'); enabled.forEach(control => { if (control.isConnected) control.disabled = false; }); }
}

document.addEventListener('click', event => {
 const button = event.target.closest('[data-action]');
 if (!button || !profile) return;
 event.preventDefault();
 void run(async () => {
  switch (button.dataset.action) {
  case 'list': await showList(button.dataset.scope || scope); break;
  case 'create': wishForm(); break;
  case 'edit': wishForm(currentWish); break;
  case 'profile': showProfile(); break;
  case 'wish': await showWish(button.dataset.id); break;
  case 'savings': await showSavings(); break;
  case 'saving': await showSaving(button.dataset.id); break;
  case 'start-saving': startSavingForm(); break;
  case 'reserve': case 'unreserve': case 'priority':
   await request(`/wishes/${currentWish.id}/${button.dataset.action}`, {method:'POST'}); await showWish(currentWish.id); break;
  case 'delete-wish':
   if (await confirmAction('Удалить желание?', 'Оно исчезнет из списков.')) { await request('/wishes/' + currentWish.id, {method:'DELETE'}); await showList(); notify('Желание удалено'); } break;
  case 'clear-photos':
   if (await confirmAction('Удалить все фото?', 'Остальные детали подарка останутся.')) { await request(`/wishes/${currentWish.id}/photos`, {method:'DELETE'}); await showWish(currentWish.id); } break;
  case 'complete-saving': case 'cancel-saving': {
   const complete = button.dataset.action === 'complete-saving';
   if (await confirmAction(complete ? 'Подарок куплен?' : 'Закрыть копилку?', complete ? 'Копилка будет отмечена как завершённая.' : 'Копилка исчезнет из активных. Бронь подарка сохраняется; её можно снять отдельно.')) {
    await request(`/savings/${currentSaving.id}/${complete ? 'complete' : 'cancel'}`, {method:'POST'}); await showSavings(); notify(complete ? 'Подарок отмечен как купленный' : 'Копилка закрыта');
   } break;
  }
  }
 });
});
document.addEventListener('submit', event => {
 const form = event.target;
 if (!['wish-form','saving-form','start-saving-form','profile-form'].includes(form.id)) return;
 event.preventDefault();
 const operation = event.submitter?.value;
 void run(async () => {
  switch (form.id) {
  case 'wish-form': await saveWish(form); break;
  case 'saving-form':
   if (!['deposit','withdraw','target'].includes(operation)) throw new Error('Выберите действие с суммой.');
   await request(`/savings/${currentSaving.id}/${operation}`, {method:'POST',body:{amount:amount(form.elements.amount.value)}}); await showSaving(currentSaving.id); notify('Копилка обновлена'); break;
  case 'start-saving-form': {
   const saving = await request('/savings', {method:'POST',body:{wish_id:currentWish.id,target:amount(form.elements.target.value)}}); await showSaving(saving.id); break;
  }
  case 'profile-form': profile = await request('/profile', {method:'POST',body:{gender:form.elements.gender.value}}); await showList(); break;
  }
 });
});
document.addEventListener('change', event => {
 if (event.target.name === 'photos') { const form=event.target.form; form.dataset.basePhotos=Number(form.dataset.basePhotos)+Number(form.dataset.uploaded); form.dataset.uploaded='0'; }
});
document.querySelector('.brand').addEventListener('click', event => { event.preventDefault(); if (profile) void run(() => showList()); });

async function boot() {
 if (!initData) {
  const diagnostics = `SDK ${webApp ? 'загружен' : 'не загружен'}; параметры запуска ${launchParams.has('tgWebAppPlatform') ? 'есть' : 'отсутствуют'}.`;
  replacePage(`<section class="empty"><h1>Откройте GiftBot в Telegram</h1><p>Telegram не передал данные входа. Закройте это окно, отправьте боту /start и нажмите кнопку «Открыть приложение» под новым сообщением.</p><p class="hint">Обычная ссылка, даже во встроенном браузере Telegram, не выполняет вход.</p><p class="hint">Диагностика: ${diagnostics}</p></section>`);
  return;
 }
 try { const me = await request('/me'); profile = me.profile; if (profile) await showList(); else registration(); }
 catch (error) { replacePage(`<section class="empty"><h1>Не удалось войти</h1><p>${esc(error.message)}</p><button id="retry">Повторить</button></section>`); document.querySelector('#retry').addEventListener('click', () => void run(boot)); }
}
webApp?.ready();
webApp?.expand();
void boot();
