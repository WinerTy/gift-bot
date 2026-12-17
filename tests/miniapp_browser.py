# /// script
# dependencies = ["playwright"]
# ///
"""Browser smoke test with a mocked Telegram session/API, no bot token required.

Start the embedded web directory on localhost, then run with uv:
  uv run tests/miniapp_browser.py --url http://127.0.0.1:8765
"""
import argparse
import base64
import copy
import json
import os
from pathlib import Path
import tempfile
from urllib.parse import urlsplit, parse_qs

from playwright.sync_api import sync_playwright, expect

parser = argparse.ArgumentParser()
parser.add_argument('--url', default='http://127.0.0.1:8765')
args = parser.parse_args()
PNG = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jK1cAAAAASUVORK5CYII=')

with sync_playwright() as playwright:
    edge = Path(os.environ.get('PROGRAMFILES(X86)', 'C:/Program Files (x86)')) / 'Microsoft/Edge/Application/msedge.exe'
    launch = {'executable_path': str(edge)} if edge.exists() else {}
    browser = playwright.chromium.launch(headless=True, **launch)
    context = browser.new_context(viewport={'width': 390, 'height': 844}, device_scale_factor=1)
    context.route('https://telegram.org/**', lambda route: route.fulfill(content_type='application/javascript', body="window.Telegram={WebApp:{initData:'test-session',ready(){},expand(){}}};"))
    page = context.new_page()
    errors = []
    page.on('pageerror', lambda error: errors.append(str(error)))
    wishes = []
    savings = []
    counters = {'create': 0, 'photo': 0}
    fail_second_photo = [True]

    def api(route):
        request = route.request
        parsed = urlsplit(request.url)
        path = parsed.path.removeprefix('/api')
        method = request.method
        status = 200
        result = {}
        assert request.headers.get('authorization') == 'tma test-session'
        data = request.post_data_json if request.headers.get('content-type', '').startswith('application/json') else {}
        if path == '/me':
            result = {'profile': {'id': 1, 'name': 'Саша', 'telegram_id': 42, 'gender': 'unknown'}}
        elif path == '/wishes' and method == 'GET':
            scope = parse_qs(parsed.query).get('scope', ['my'])[0]
            result = [copy.deepcopy(w) for w in wishes if scope != 'partner']
        elif path == '/wishes' and method == 'POST':
            counters['create'] += 1
            item = {**data, 'id': len(wishes) + 1, 'photos': 0, 'can_edit': True, 'is_owner': True, 'priority': False, 'reserved': False, 'reserved_by_me': False}
            wishes.append(item)
            result = copy.deepcopy(item)
            status = 201
        elif path.startswith('/wishes/'):
            parts = path.strip('/').split('/')
            item = next(w for w in wishes if w['id'] == int(parts[1]))
            if len(parts) == 2:
                if method == 'GET': result = {'wish': copy.deepcopy(item), 'saving': next((s for s in savings if s['wish_id'] == item['id'] and s['status'] != 'cancelled'), None)}
                elif method == 'PUT': item.update(data); result = copy.deepcopy(item)
                elif method == 'DELETE': wishes.remove(item); result = {'ok': True}
            elif parts[2] == 'photos':
                if method == 'GET': route.fulfill(content_type='image/png', body=PNG); return
                if method == 'POST':
                    counters['photo'] += 1
                    if counters['photo'] == 2 and fail_second_photo[0]:
                        fail_second_photo[0] = False; status = 502; result = {'error': 'Временная ошибка фото'}
                    else: item['photos'] += 1; result = copy.deepcopy(item)
                elif method == 'DELETE': item['photos'] = 0; result = copy.deepcopy(item)
            elif parts[2] == 'priority': item['priority'] = not item['priority']; result = copy.deepcopy(item)
        elif path == '/savings':
            if method == 'GET': result = [copy.deepcopy(s) for s in savings if s['status'] == 'active']
            else:
                item = {'id': len(savings) + 1, 'wish_id': data['wish_id'], 'title': wishes[0]['title'], 'shared': True, 'target': data['target'], 'saved': 0, 'status': 'active', 'contributions': []}
                savings.append(item); result = copy.deepcopy(item)
        elif path.startswith('/savings/'):
            parts = path.strip('/').split('/')
            item = next(s for s in savings if s['id'] == int(parts[1]))
            if len(parts) > 2:
                op = parts[2]
                if op == 'deposit': item['saved'] += data['amount']
                elif op == 'withdraw': item['saved'] -= data['amount']
                elif op == 'target': item['target'] = data['amount']
                elif op == 'complete': item['status'] = 'completed'
                elif op == 'cancel': item['status'] = 'cancelled'
            result = copy.deepcopy(item)
        else:
            raise AssertionError(f'unexpected request: {method} {path}')
        route.fulfill(status=status, content_type='application/json', body=json.dumps(result, ensure_ascii=False))

    context.route('**/api/**', api)
    page.goto(args.url)
    page.wait_for_load_state('networkidle')
    expect(page.get_by_role('heading', name='Мои желания')).to_be_visible()
    page.get_by_role('button', name='＋ Добавить желание').click()
    page.get_by_label('Название').fill('Фотоаппарат <img src=x onerror=alert(1)>')
    page.get_by_label('Описание').fill('Для наших поездок. Компактный, чёрного цвета.')
    page.get_by_label('Цена, ₽', exact=True).fill('35000,50')
    page.get_by_label('Кто увидит').select_option('shared')
    page.get_by_label('Ссылки').fill('https://example.com/camera')
    page.locator('input[type=file]').set_input_files([
        {'name': 'one.png', 'mimeType': 'image/png', 'buffer': PNG},
        {'name': 'two.png', 'mimeType': 'image/png', 'buffer': PNG},
    ])
    page.get_by_role('button', name='Сохранить желание').click()
    expect(page.locator('#notice')).to_contain_text('Не все фото добавлены')
    assert counters['create'] == 1 and wishes[0]['photos'] == 1
    page.get_by_role('button', name='Сохранить желание').click()
    expect(page.get_by_role('heading', level=1)).to_contain_text('Фотоаппарат')
    assert counters['create'] == 1 and wishes[0]['photos'] == 2
    assert wishes[0]['price'] == 3500050
    expect(page.locator('.gallery img')).to_have_count(2)
    assert page.locator('img[onerror]').count() == 0
    page.get_by_role('button', name='Редактировать', exact=True).click()
    page.get_by_label('Название').fill('Фотоаппарат для наших поездок')
    page.get_by_role('button', name='Сохранить желание').click()
    expect(page.get_by_role('heading', name='Фотоаппарат для наших поездок')).to_be_visible()
    page.get_by_role('button', name='★ Сейчас актуально').click()
    expect(page.get_by_text('★ В приоритете', exact=True)).to_be_visible()
    output = Path(tempfile.mkdtemp(prefix='giftbot-browser-'))
    page.screenshot(path=str(output / 'wish-mobile.png'), full_page=True)
    assert page.evaluate('document.documentElement.scrollWidth <= window.innerWidth'), 'mobile page overflows'
    page.get_by_role('button', name='Начать копить').click()
    page.get_by_role('button', name='Создать копилку').click()
    expect(page.get_by_role('heading', name='Уже отложено')).to_be_visible()
    page.get_by_label('Сумма, ₽').fill('500,25')
    page.get_by_role('button', name='Пополнить', exact=True).click()
    expect(page.locator('#notice')).to_contain_text('Копилка обновлена')
    assert savings[0]['saved'] == 50025
    page.get_by_role('button', name='Подарок куплен', exact=True).click()
    expect(page.get_by_role('dialog')).to_be_visible()
    page.get_by_role('button', name='Подтвердить').click()
    expect(page.get_by_role('heading', name='На что будем копить?')).to_be_visible()
    page.get_by_role('button', name='Мои', exact=True).click()
    expect(page.get_by_role('button', name='Фотоаппарат для наших поездок')).to_be_visible()
    page.screenshot(path=str(output / 'list-mobile.png'), full_page=True)
    page.get_by_role('button', name='Фотоаппарат для наших поездок').click()
    page.get_by_role('button', name='Удалить все фото').click()
    page.get_by_role('button', name='Подтвердить').click()
    expect(page.locator('.gallery img')).to_have_count(0)
    page.get_by_role('button', name='Удалить желание', exact=True).click()
    page.get_by_role('button', name='Подтвердить').click()
    expect(page.get_by_role('heading', name='Здесь пока нет желаний')).to_be_visible()
    page.emulate_media(color_scheme='dark')
    page.screenshot(path=str(output / 'empty-dark.png'), full_page=True)
    assert not errors, errors
    other = browser.new_context(viewport={'width': 390, 'height': 844})
    other.route('https://telegram.org/**', lambda route: route.fulfill(content_type='application/javascript', body='window.Telegram={WebApp:{initData:"",ready(){},expand(){}}};'))
    unauth = other.new_page()
    unauth.goto(args.url)
    unauth.wait_for_load_state('networkidle')
    expect(unauth.get_by_role('heading', name='Откройте GiftBot в Telegram')).to_be_visible()
    other.close()
    context.close()
    browser.close()
    print('Browser checks passed: create/edit, photo retry without duplicates, priority, savings deposit/completion, photo clear, wish deletion, mobile overflow, untrusted text, missing Telegram session.')
    print('Screenshots:', output)
