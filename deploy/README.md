# Два экземпляра на сервере с 3x-ui и собственными доменами

Без Cloudflare и без перенастройки Xray. Nginx уже установлен на сервере.

| Экземпляр | Публичный адрес | Порт приложения на хосте | Compose-проект |
| --- | --- | --- | --- |
| Первый | `https://gift.winerty.ru:9443` | `127.0.0.1:8082` | `giftbot-one` |
| Второй | `https://gift.hellsoon.ru:9443` | `127.0.0.1:8083` | `giftbot-two` |

Порты `443`, `8443` и занятый Docker-порт `8081` не используются этими экземплярами. Оба домена обслуживаются одним Nginx на `9443` с разными сертификатами и upstream. Порт `80` используется только для выдачи/продления сертификатов через существующий Nginx.

Ниже команды выполняются **на VPS** из корня загруженного проекта, например `/opt/giftbot`. Это инструкция для Debian/Ubuntu с системными Nginx, Certbot и Docker Compose. Не запускайте эти команды в локальном Windows-терминале без подключения по SSH.

## 1. DNS и предварительная проверка

У DNS-провайдеров добавьте записи:

```text
gift.winerty.ru  A  185.242.245.230
gift.hellsoon.ru A  185.242.245.230
```

При редактировании зоны обычно поле имени — `gift`, а не полное имя. Не меняйте DNS-записи VPN и NS-серверы доменов. Если для этих поддоменов уже есть CNAME, сначала разберите конфликт: A и CNAME для одного имени сосуществовать не должны. AAAA добавляйте только после отдельной настройки IPv6; эти шаблоны Nginx слушают IPv4.

Проверьте DNS:

```sh
getent ahostsv4 gift.winerty.ru
getent ahostsv4 gift.hellsoon.ru
```

Оба имени должны разрешаться на этот VPS. Порт `80/TCP` должен оставаться доступен из интернета для ACME. В firewall VPS и панели хостинга разрешите входящий `9443/TCP`. Не открывайте `8082`/`8083` наружу и не меняйте существующие правила SSH/VPN. Не включайте новый firewall вслепую.

Перед запуском убедитесь, что порты и имена проектов всё ещё свободны:

```sh
sudo ss -ltnp '( sport = :9443 or sport = :8082 or sport = :8083 )'
docker compose ls
```

Если `giftbot-one` или `giftbot-two` уже используются другим приложением, выберите другие имена проектов во всех следующих командах. Не останавливайте неизвестный контейнер на `8081`.

Проверьте локально `sudo nginx -T`: инструкция предполагает, что внутри блока `http` подключён `/etc/nginx/conf.d/*.conf`. Если используется другая структура, подключите новые server-блоки через существующую HTTP-конфигурацию, а не через `stream`. Убедитесь, что для этих двух имён нет конфликтующих HTTP-vhost. Весь вывод `nginx -T` не публикуйте: чужие конфиги могут содержать секреты.

## 2. Конфиги экземпляров

Скопируйте только если рабочих файлов ещё нет:

```sh
cp -n deploy/bot-one.yaml.example config/bot-one.yaml
cp -n deploy/bot-two.yaml.example config/bot-two.yaml
cp -n deploy/one.env.example .env.one
cp -n deploy/two.env.example .env.two
```

В каждом YAML замените токен и `allowed_ids`. Токены должны быть разными. Публичные URL уже указаны вместе с портом `9443`; не убирайте его из `mini_app.url`.

Разрешите чтение контейнерному GID `10001`, не раскрывая токены всем пользователям:

```sh
sudo chown root:10001 config/bot-one.yaml config/bot-two.yaml
sudo chmod 640 config/bot-one.yaml config/bot-two.yaml
```

**Если нужны текущие желания из локальной `sqlite.db`, до первого запуска перенесите базу в соответствующий Docker-том.** Сначала остановите процесс, который её использует, и сделайте согласованную резервную копию. Эти команды не импортируют старую базу: по умолчанию каждый экземпляр начинает с пустого собственного тома. Копия базы в `/data` должна быть доступна UID/GID `10001:10001` для записи.

**Перед серверным запуском остановите локальные/другие polling-процессы с этими токенами.** Локальный тестовый бот может всё ещё работать на вашем ПК.

Соберите один общий образ и запустите два проекта:

```sh
docker compose --env-file .env.one -p giftbot-one -f compose.yaml -f compose.miniapp.yaml build bot

docker compose --env-file .env.one -p giftbot-one -f compose.yaml -f compose.miniapp.yaml up -d

docker compose --env-file .env.two -p giftbot-two -f compose.yaml -f compose.miniapp.yaml up -d
```

Проверьте оба сервера:

```sh
curl --fail http://127.0.0.1:8082/healthz
curl --fail http://127.0.0.1:8083/healthz
```

Ожидается `{"ok":true}`. Если контейнер перезапускается, сначала посмотрите его логи:

```sh
docker compose --env-file .env.one -p giftbot-one -f compose.yaml -f compose.miniapp.yaml logs --tail 100 bot
docker compose --env-file .env.two -p giftbot-two -f compose.yaml -f compose.miniapp.yaml logs --tail 100 bot
```

## 3. HTTP-конфигурация для сертификатов

Сохраните резервную копию текущего Nginx (архив содержит настройки сервера, не публикуйте его):

```sh
sudo sh -c 'umask 077; tar -czf "/root/nginx-before-giftbot-$(date +%Y%m%d-%H%M%S).tar.gz" /etc/nginx'
sudo mkdir -p /var/www/giftbot-acme/.well-known/acme-challenge
```

Установите **только ACME-конфиг**. Не копируйте HTTPS-конфиг до получения сертификатов: `nginx -t` отклонит отсутствующие файлы сертификатов.

```sh
sudo test ! -e /etc/nginx/conf.d/giftbot-acme.conf && sudo install -m 644 deploy/nginx/giftbot-acme.conf /etc/nginx/conf.d/giftbot-acme.conf
sudo nginx -t && sudo systemctl reload nginx
```

Если целевой файл уже существует, не перезаписывайте его вслепую — сравните содержимое. При ошибке или предупреждении о конфликтующем имени сервера остановитесь и разберите конфигурацию. Для исправления файла используйте reload после успешного `nginx -t`, а не остановку Nginx.

Проверьте, что новые vhost действительно обслуживают challenge:

```sh
printf 'giftbot-acme-ok\n' | sudo tee /var/www/giftbot-acme/.well-known/acme-challenge/probe
curl --fail http://gift.winerty.ru/.well-known/acme-challenge/probe
curl --fail http://gift.hellsoon.ru/.well-known/acme-challenge/probe
```

В обоих ответах должно быть `giftbot-acme-ok`. До исправления DNS/маршрутизации не запускайте повторные попытки выдачи сертификатов.

## 4. Получение сертификатов

Если Certbot не установлен, на Debian/Ubuntu установите пакет `certbot`; существующий Nginx переустанавливать не нужно:

```sh
sudo apt-get update
sudo apt-get install -y certbot
```

Если уже используется другая установка Certbot (например, snap), используйте её и не устанавливайте второй экземпляр.

Получите два отдельных сертификата:

```sh
sudo certbot certonly --webroot -w /var/www/giftbot-acme --cert-name gift.winerty.ru -d gift.winerty.ru
sudo certbot certonly --webroot -w /var/www/giftbot-acme --cert-name gift.hellsoon.ru -d gift.hellsoon.ru
```

**Не используйте `--standalone`: порт 80 уже занят Nginx. Не используйте `certbot --nginx` в этой схеме:** автонастройка может попытаться добавить HTTPS на занятый Xray порт 443. Режим `certonly --webroot` не меняет конфигурацию Nginx и не останавливает его.

## 5. HTTPS на 9443

После успешной выдачи обоих сертификатов:

```sh
sudo test ! -e /etc/nginx/conf.d/giftbot-https.conf && sudo install -m 644 deploy/nginx/giftbot-https.conf /etc/nginx/conf.d/giftbot-https.conf
sudo nginx -t && sudo systemctl reload nginx
```

Снова не перезаписывайте существующий файл без проверки. Исходные конфиги Nginx/Xray и их порты не заменяются.

Проверка:

```sh
curl --fail https://gift.winerty.ru:9443/healthz
curl --fail https://gift.hellsoon.ru:9443/healthz
```

Проверьте адреса и с другого устройства: локальная проверка на VPS не доказывает доступность порта через firewall хостинга. Если localhost работает, а публичный URL нет, проверьте DNS, firewall и логи Nginx.

После этого в личном чате с каждым ботом отправьте `/start` и нажмите «Открыть приложение». Проверку входа проводите именно кнопкой, не обычной ссылкой.

## 6. Продление сертификатов

Не удаляйте HTTP-vhost и каталог webroot: они нужны для продления. Подключите deploy-hook, который перечитает Nginx только после обновления одного из сертификатов GiftBot:

```sh
sudo install -d -m 755 /etc/letsencrypt/renewal-hooks/deploy
sudo test ! -e /etc/letsencrypt/renewal-hooks/deploy/giftbot-reload-nginx && sudo install -m 755 deploy/certbot-reload-giftbot.sh /etc/letsencrypt/renewal-hooks/deploy/giftbot-reload-nginx
```

Проверьте продление и hook:

```sh
sudo certbot renew --cert-name gift.winerty.ru --dry-run --run-deploy-hooks
sudo certbot renew --cert-name gift.hellsoon.ru --dry-run --run-deploy-hooks
```

Убедитесь, что существующая установка Certbot запускает `renew` по расписанию. Для пакета Debian/Ubuntu:

```sh
systemctl list-timers --all
sudo systemctl enable --now certbot.timer
```

Если уже настроен snap/cron или другое расписание, не добавляйте дублирующий запуск. Контролируйте ошибки продления: успешно полученный однажды сертификат не означает, что он будет продлеваться без доступного DNS и порта 80.

## Обновление и данные

Для обновления кода соберите общий образ, затем повторите `up -d` обоих проектов. При изменении YAML используйте `up -d --force-recreate`. Для управления всегда сохраняйте env-файл, имя проекта и оба `-f`.

Базы находятся в `giftbot-one_data` и `giftbot-two_data`. Делайте резервные копии. `down` сохраняет данные, **`down -v` удаляет том**. Не копируйте одну активно изменяемую SQLite-базу между работающими экземплярами.

## Границы проверки

Шаблоны рассчитаны на предоставленную схему портов сервера. Приложение и Compose можно проверить локально, но окончательный `nginx -t`, выпуск сертификатов, firewall и вход из Telegram проверяются на VPS. Эти файлы сами ничего не меняют на сервере и не открывают порты.
