# /// script
# dependencies = ["playwright"]
# ///
"""Check Telegram launch-data handoff; all API responses are fixtures, no real credentials."""
import argparse
import json
import os
from pathlib import Path
from urllib.parse import urlencode

from playwright.sync_api import sync_playwright, expect

parser = argparse.ArgumentParser()
parser.add_argument('--url', default='http://127.0.0.1:8080')
parser.add_argument('--sdk', choices=['blocked', 'empty', 'real'], default='blocked')
args = parser.parse_args()
raw_data = urlencode({'user': json.dumps({'id': 42, 'first_name': 'Test User'}), 'auth_date': '1797480994', 'hash': '0' * 64})
fragment = urlencode({'tgWebAppData': raw_data, 'tgWebAppVersion': '8.0', 'tgWebAppPlatform': 'tdesktop'})

with sync_playwright() as p:
    edge = Path(os.environ.get('PROGRAMFILES(X86)', 'C:/Program Files (x86)')) / 'Microsoft/Edge/Application/msedge.exe'
    browser = p.chromium.launch(headless=True, **({'executable_path': str(edge)} if edge.exists() else {}))
    context = browser.new_context(viewport={'width': 390, 'height': 844})
    if args.sdk == 'blocked':
        context.route('https://telegram.org/**', lambda route: route.abort())
    elif args.sdk == 'empty':
        context.route('https://telegram.org/**', lambda route: route.fulfill(content_type='application/javascript', body='window.Telegram={WebApp:{initData:"",ready(){},expand(){}}};'))
    auth_requests = []

    def api(route):
        auth = route.request.headers.get('authorization')
        auth_requests.append(auth == 'tma ' + raw_data)
        if route.request.url.endswith('/api/me'):
            result = {'profile': {'id': 1, 'name': 'Test User', 'telegram_id': 42, 'gender': 'unknown'}}
        else:
            result = []
        route.fulfill(content_type='application/json', body=json.dumps(result))

    context.route('**/api/**', api)
    page = context.new_page()
    page.goto(args.url.rstrip('/') + '/#' + fragment, wait_until='domcontentloaded')
    try:
        expect(page.get_by_role('heading', name='Мои желания', exact=True)).to_be_visible(timeout=5000)
        assert auth_requests and all(auth_requests), 'raw launch data was not passed unchanged to API'
        print('PASS:', args.sdk, 'SDK; Telegram launch data reached API unchanged.')
        count = len(auth_requests)
        plain = context.new_page()
        plain.goto(args.url, wait_until='domcontentloaded')
        expect(plain.get_by_role('heading', name='Откройте GiftBot в Telegram', exact=True)).to_be_visible()
        assert len(auth_requests) == count, 'ordinary link must not authenticate'
        plain.close()
        print('PASS: ordinary link still requires Telegram launch data.')
    except Exception:
        print('FAIL:', args.sdk, 'SDK;', page.locator('h1').all_text_contents())
        print('Launch diagnostics:', page.evaluate('({sdk:!!window.Telegram?.WebApp, sdkData:!!window.Telegram?.WebApp?.initData, hashData:!!new URLSearchParams(location.hash.slice(1)).get("tgWebAppData")})'))
        raise
    finally:
        context.close()
        browser.close()
