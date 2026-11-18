-- A setting is one panel of the web app's, and settings that depend on each
-- other become one key with a JSON value, so no rule spans two keys:
-- sign_in takes the ways in and the single sign-on provider, its sealed
-- secret among them; two_factor is whether it is on and its method; and
-- personal_devices is whether members may install their own and how many.
-- A key with no row still reads as its default, so only what is there is
-- converted.
INSERT OR REPLACE INTO settings (key,value,updated_at)
  SELECT 'sign_in',json_object(
      'password',json(CASE WHEN (' '||COALESCE((SELECT settings.value FROM settings WHERE settings.key='sign_in'),'password')||' ') LIKE '% password %' THEN 'true' ELSE 'false' END),
      'sso',json_object(
        'enabled',json(CASE WHEN (' '||COALESCE((SELECT settings.value FROM settings WHERE settings.key='sign_in'),'')||' ') LIKE '% sso %' THEN 'true' ELSE 'false' END),
        'issuer',COALESCE((SELECT settings.value FROM settings WHERE settings.key='sso_issuer'),''),
        'client_id',COALESCE((SELECT settings.value FROM settings WHERE settings.key='sso_client_id'),''),
        'client_secret',COALESCE((SELECT settings.value FROM settings WHERE settings.key='sso_client_secret'),''))),
    CAST(strftime('%s','now') AS INTEGER)
  WHERE EXISTS (SELECT 1 FROM settings WHERE settings.key IN ('sign_in','sso_issuer','sso_client_id','sso_client_secret'));
INSERT OR REPLACE INTO settings (key,value,updated_at)
  SELECT 'two_factor',json_object(
      'enabled',json(CASE WHEN settings.value IN ('totp','email','either') THEN 'true' ELSE 'false' END),
      'method',CASE WHEN settings.value IN ('totp','email','either') THEN settings.value ELSE 'totp' END),
    CAST(strftime('%s','now') AS INTEGER)
  FROM settings WHERE settings.key='two_factor';
INSERT OR REPLACE INTO settings (key,value,updated_at)
  SELECT 'personal_devices',json_object(
      'enabled',json(CASE WHEN COALESCE((SELECT settings.value FROM settings WHERE settings.key='personal_devices'),'1')='0' THEN 'false' ELSE 'true' END),
      'limit',CAST(COALESCE((SELECT settings.value FROM settings WHERE settings.key='personal_limit'),'5') AS INTEGER)),
    CAST(strftime('%s','now') AS INTEGER)
  WHERE EXISTS (SELECT 1 FROM settings WHERE settings.key IN ('personal_devices','personal_limit'));
DELETE FROM settings WHERE settings.key IN ('personal_limit','sso_issuer','sso_client_id','sso_client_secret');
