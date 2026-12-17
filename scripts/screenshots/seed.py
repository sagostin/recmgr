"""Fill an empty Recording Manager with made-up demo data for screenshots.

Needs macOS (`say` records the voice) and ffmpeg. Point it at a throwaway database:
it creates customers, greetings, providers and rules, and is not meant to run twice.

    API=http://localhost:8080 EMAIL=admin@example.test PASSWORD=... python3 scripts/screenshots/seed.py

It writes the ids it made to $WORK/ids.json for capture.js.
"""
import json, os, subprocess, sys, uuid, http.cookiejar, urllib.request

B = os.environ.get('API', 'http://localhost:8080')
EMAIL, pw = os.environ.get('EMAIL', ''), os.environ.get('PASSWORD', '')
D = os.path.abspath(os.environ.get('WORK', '.screenshots-work'))
if not EMAIL or not pw:
    sys.exit('Set EMAIL and PASSWORD to an admin account.')
os.makedirs(D, exist_ok=True)
def ff(*args): subprocess.run(['ffmpeg', '-loglevel', 'error', '-y', *args], check=True)
# Generated stand-ins for music and effects, so no third-party audio is needed.
ff('-f', 'lavfi', '-i', 'sine=f=261.63:d=40', '-f', 'lavfi', '-i', 'sine=f=329.63:d=40', '-f', 'lavfi', '-i', 'sine=f=392:d=40', '-f', 'lavfi', '-i', 'sine=f=523.25:d=40',
   '-filter_complex', '[0][1][2][3]amix=inputs=4,volume=0.6,tremolo=f=0.25:d=0.5,afade=t=in:d=3,afade=t=out:st=36:d=4,aecho=0.8:0.7:400:0.3', '-ar', '44100', '-ac', '2', os.path.join(D, 'Calm pad loop.wav'))
ff('-f', 'lavfi', '-i', 'sine=f=880:d=1.2', '-f', 'lavfi', '-i', 'sine=f=1318.5:d=1.2', '-filter_complex', '[0][1]amix=inputs=2,afade=t=out:st=0.1:d=1.1,aecho=0.8:0.6:120:0.4', os.path.join(D, 'Soft chime.wav'))
ff('-f', 'lavfi', '-i', 'sine=f=196:d=60', '-f', 'lavfi', '-i', 'sine=f=246.94:d=60', '-f', 'lavfi', '-i', 'sine=f=293.66:d=60',
   '-filter_complex', '[0][1][2]amix=inputs=3,tremolo=f=2:d=0.3,afade=t=in:d=2,afade=t=out:st=56:d=4', '-ac', '2', os.path.join(D, 'Bright hold theme.wav'))
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def req(m, p, data=None, ctype='application/json'):
    r = urllib.request.Request(B + p, method=m, data=data, headers={'Content-Type': ctype, 'Origin': B})
    try:
        t = op.open(r, timeout=120).read().decode()
    except urllib.error.HTTPError as e:
        print('ERR', m, p, e.code, e.read().decode()[:400]); sys.exit(1)
    return json.loads(t) if t.strip() else None
def call(m, p, body=None): return req(m, p, json.dumps(body).encode() if body is not None else None)
def upload(p, path, fields=None, name='file'):
    bnd = uuid.uuid4().hex; out = b''
    for k, v in (fields or {}).items():
        out += f'--{bnd}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n'.encode()
    out += f'--{bnd}\r\nContent-Disposition: form-data; name="{name}"; filename="{os.path.basename(path)}"\r\nContent-Type: audio/wav\r\n\r\n'.encode() + open(path, 'rb').read() + f'\r\n--{bnd}--\r\n'.encode()
    return req('POST', p, out, 'multipart/form-data; boundary=' + bnd)
def speak(text, voice='Samantha'):
    f = os.path.join(D, uuid.uuid4().hex)
    subprocess.run(['say', '-v', voice, '-r', '175', '-o', f + '.aiff', text], check=True)
    subprocess.run(['ffmpeg', '-loglevel', 'error', '-y', '-i', f + '.aiff', '-ar', '24000', '-ac', '1', f + '.wav'], check=True)
    return f + '.wav'
def record(gid, voice='Samantha', skip=()):
    g = call('GET', f'/api/greetings/{gid}')
    i = 0
    for s in g['sections']:
        for b in s['blocks']:
            if b['kind'] != 'speech': continue
            i += 1
            if i in skip: continue
            upload(f"/api/blocks/{b['id']}/upload", speak(b['spec']['text'], voice))
    return call('GET', f'/api/greetings/{gid}')

call('POST', '/api/auth/login', {'email': EMAIL, 'password': pw})
call('PUT', '/api/me', {'name': 'Jordan Lee'})

# A TTS provider for the greetings to name. The key is a placeholder: the audio is
# uploaded below, never generated through it.
call('POST', '/api/providers', {'id': 'openai', 'label': 'OpenAI', 'kind': 'tts', 'type': 'openai', 'base_url': 'https://api.openai.com/v1', 'api_key': 'placeholder-not-a-key', 'model': 'gpt-4o-mini-tts'})

for rule in ['Write phone numbers digit by digit, grouped with commas, for example "six oh four, five five five, zero one four two".',
             'Spell out websites and emails the way they are spoken: "harbourview dental dot C A".',
             'Write times as "9 A M" and days in full ("Monday to Friday").',
             'Keep each sentence under 20 words so the voice can breathe.']:
    call('POST', '/api/writing-rules', {'instruction': rule, 'providers': [], 'enabled': True})
for w, s in [('IVR', 'I V R'), ('St.', 'Street'), ('Ste.', 'Suite')]:
    call('POST', '/api/pronunciations', {'word': w, 'say_as': s})

def customer(name, **profile):
    return call('POST', '/api/customers', {'name': name, 'profile': profile})['id']
def project(cid, name, desc=''):
    return call('POST', '/api/projects', {'customer_id': cid, 'name': name, 'description': desc})['id']
def greeting(cid, pid, name, tags, script, extra_vars=None):
    g = call('POST', '/api/greetings', {'customer_id': cid, 'project_id': pid, 'name': name, 'tags': tags, 'script': script, 'provider': 'openai', 'voice': 'nova'})
    if extra_vars:
        v = dict(g['variables']); v.update(extra_vars)
        call('PUT', f"/api/greetings/{g['id']}", {'variables': v})
    return g['id']

hv = customer('Harbourview Dental', industry='Dental clinic', phone='604-555-0142', website='harbourviewdental.ca', email='hello@harbourviewdental.ca',
              address='210 Marine Dr., Ste. 4, North Vancouver', business_hours='Mon-Fri 8am-5pm', tone='warm and reassuring',
              departments='Appointments, Billing and insurance, Dental emergencies')
for w, s in [('Nguyen', 'Win'), ('harbourviewdental.ca', 'harbourview dental dot C A'), ('604-555-0142', 'six oh four, five five five, zero one four two'),
             ('Mon-Fri 8am-5pm', 'Monday to Friday, 8 A M to 5 P M')]:
    call('POST', '/api/pronunciations', {'word': w, 'say_as': s, 'customer_id': hv})
hvp = project(hv, 'Main line', 'Auto attendant for the front desk number')
day = greeting(hv, hvp, 'Business hours', ['day'], '''# Welcome

Thank you for calling {{company}}. [pause 500ms] We're glad you called.

# Menu

For appointments, press 1. [pause 400ms] For billing and insurance, press 2. [pause 400ms] If you have a dental emergency, press 3.

To hear our hours and address again, press 9.

# Closing

You can also book online any time at {{website}}. [pause 300ms] Please stay on the line and the next member of our team will be right with you.
''')
record(day)
pad = upload('/api/library', os.path.join(D, 'Calm pad loop.wav'), {'tags': 'hold,calm', 'source': 'Made in-house', 'license': 'Owned', 'attribution': 'Harbourview demo'})['added'][0]
f = call('POST', f"/api/greetings/{day}/library/{pad['id']}")
call('POST', f'/api/greetings/{day}/layers', {'file_id': f['id'], 'track': 0, 'anchor_block_id': '', 'offset_ms': 0, 'loop': True, 'volume_db': -16, 'fade_in_ms': 1500, 'fade_out_ms': 2500, 'duck': True, 'duck_db': -12})
call('PUT', f'/api/greetings/{day}', {'settings': {**call('GET', f'/api/greetings/{day}')['settings'], 'lead_in_ms': 1500, 'tail_ms': 2000}})

ah = greeting(hv, hvp, 'After hours', ['after-hours'], '''# Closed

Thank you for calling {{company}}. Our office is now closed.

Our hours are {{business_hours}}. [pause 400ms] You can reach us by email at {{email}}.

# Emergencies

If you are a patient with a dental emergency, please call {{emergency_line}} and Dr. Nguyen or the doctor on call will help you.

Otherwise, please leave a message after the tone and we'll call you back the next business day.
''', {'emergency_line': '604-555-0199'})
record(ah)
s = call('GET', f'/api/greetings/{ah}')['script'].replace("we'll call you back the next business day.", "a member of our team will call you back first thing the next business day.")
call('PUT', f'/api/greetings/{ah}', {'script': s})

hol = greeting(hv, hvp, 'Christmas closure', ['holiday'], '''# Holiday

Thank you for calling {{company}}. Our office is closed for {{holiday_name}} and reopens on {{reopen_date}}.

For a dental emergency, please call {{emergency_line}}. [pause 300ms] From all of us, happy holidays.
''', {'holiday_name': 'the Christmas holidays', 'reopen_date': 'Monday, January 4th', 'emergency_line': '604-555-0199'})

ng = customer('Northgate Plumbing & Heating', industry='Plumbing and heating', phone='250-555-0177', website='northgateplumbing.com', business_hours='Mon-Sat 7am-6pm', tone='friendly and direct')
ngp = project(ng, 'Main line')
ngd = greeting(ng, ngp, 'Business hours', ['day'], '''# Welcome

Thanks for calling {{company}}. [pause 400ms] For a burst pipe, no heat or another emergency, press 1 for our on-call technician.

To book a service visit, press 2. For quotes and billing, press 3.
''')
record(ngd, 'Daniel')
greeting(ng, ngp, 'Voicemail', ['voicemail'], '''# Voicemail

You've reached {{company}}. Leave your name, number and address, and we'll call you back within the hour.
''')

sm = customer('Summit Law Group', industry='Law firm', phone='403-555-0110', website='summitlaw.ca', business_hours='Mon-Fri 9am-5pm', tone='calm and professional')
smp = project(sm, 'Holiday 2027', 'Seasonal closure messages')
smh = greeting(sm, smp, 'New Year closure', ['holiday'], '''# Holiday

You've reached {{company}}. Our offices are closed for {{holiday_name}} and reopen on {{reopen_date}}.

If this is about an urgent court matter, please press 1 to reach the lawyer on call.
''', {'holiday_name': "New Year's Day", 'reopen_date': 'Tuesday, January 2nd'})
record(smh, 'Moira')

cr = customer('Cedar Ridge Veterinary', industry='Veterinary clinic', phone='778-555-0133', website='cedarridgevet.ca', business_hours='Mon-Fri 8am-7pm, Sat 9am-2pm', tone='warm')
crp = project(cr, 'Main line')
cedar = greeting(cr, crp, 'Business hours', ['day'], '''# Welcome

Thank you for calling {{company}}. If your pet needs urgent care, press 1 now.

For appointments, press 2. For prescription refills, press 3.

Our hours are {{business_hours}}. You can also book online at {{website}}, or call us back at {{phone}}.
''')
upload('/api/library', os.path.join(D, 'Soft chime.wav'), {'tags': 'chime,transition', 'kind': 'effect', 'source': 'Freesound', 'license': 'CC0'})
upload('/api/library', os.path.join(D, 'Bright hold theme.wav'), {'tags': 'hold,upbeat', 'kind': 'music', 'source': 'Pixabay', 'license': 'Pixabay Content License', 'customer_id': ng})

sh = call('POST', '/api/shares', {'customer_id': hv, 'scope': 'project', 'project_id': hvp, 'title': 'Harbourview Dental: phone greetings', 'message': 'Here are the new greetings for your main line. Have a listen and let us know if anything needs changing.', 'allow_requests': True, 'expires_in_days': 30})
tok = sh.get('token') or sh.get('share', {}).get('token')
req('POST', f'/api/share/{tok}/requests', json.dumps({'greeting_id': day, 'name': 'Priya Shah', 'email': 'priya@harbourviewdental.ca', 'message': "We're now open Saturdays 9 to 1 starting next month. Could the greeting mention that?", 'section': 'Closing', 'quote': 'Please stay on the line', 'variables': {'business_hours': 'Mon-Fri 8am-5pm, Sat 9am-1pm'}}).encode())
rs = call('GET', '/api/requests')
rid = (rs.get('requests', rs) if isinstance(rs, dict) else rs)[0]['id']
call('POST', f'/api/requests/{rid}/comments', {'body': "Thanks Priya, we'll update the hours and send you a new version to approve this week."})
json.dump({'harbourview': hv, 'project': hvp, 'day': day, 'after_hours': ah, 'holiday': hol, 'share_token': tok, 'request': rid,
           'northgate': ng, 'cedar_day': cedar}, open(os.path.join(D, 'ids.json'), 'w'), indent=1)
print(json.dumps(json.load(open(os.path.join(D, 'ids.json'))), indent=1))
