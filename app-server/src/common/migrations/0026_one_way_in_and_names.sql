-- Sign-in is one way in, a password or single sign-on, never both; 2FA is one
-- method for everybody, off, TOTP or an emailed code, with no switch of a
-- person's own; and a person's name is a first and a last name.
-- Both ways on before stays a password: the owner can still sign in.
UPDATE settings SET value=json_object(
    'method',CASE WHEN json_extract(settings.value,'$.password') THEN 'password' ELSE 'sso' END,
    'sso',json_object(
      'issuer',COALESCE(json_extract(settings.value,'$.sso.issuer'),''),
      'client_id',COALESCE(json_extract(settings.value,'$.sso.client_id'),''),
      'client_secret',COALESCE(json_extract(settings.value,'$.sso.client_secret'),'')))
  WHERE settings.key='sign_in';
-- Email or TOTP, the person's choice, becomes TOTP.
UPDATE settings SET value=json_object(
    'method',CASE WHEN NOT json_extract(settings.value,'$.enabled') THEN 'off'
                  WHEN json_extract(settings.value,'$.method')='email' THEN 'email' ELSE 'totp' END)
  WHERE settings.key='two_factor';

ALTER TABLE users ADD COLUMN first_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN last_name TEXT NOT NULL DEFAULT '';
-- A name that was only the address, or the part before its @, is no name.
UPDATE users SET
    first_name=CASE WHEN instr(users.name,' ')>0 THEN substr(users.name,1,instr(users.name,' ')-1) ELSE users.name END,
    last_name=CASE WHEN instr(users.name,' ')>0 THEN trim(substr(users.name,instr(users.name,' ')+1)) ELSE '' END
  WHERE users.name NOT IN ('',users.email,substr(users.email,1,instr(users.email,'@')-1));
ALTER TABLE users DROP COLUMN name;
ALTER TABLE users DROP COLUMN email_codes;
