# SPDX-License-Identifier: GPL-3.0-only
"""Generate the versioned Natara OpenAPI contract; no external dependencies."""
import json
from pathlib import Path
root = Path(__file__).resolve().parents[1]
ref = lambda name: {'$ref': '#/components/schemas/'+name}
obj = lambda props, required=(): {'type':'object','properties':props,'required':list(required),'additionalProperties':False}
arr = lambda item: {'type':'array','items':item}
nullable = lambda schema: {'anyOf':[schema,{'type':'null'}]}
string={'type':'string'}
boolean={'type':'boolean'}
integer={'type':'integer','minimum':1}
id_schema={'type':'integer','minimum':1,'maximum':2147483647}
lang={'type':'string','enum':['en','ko','ja','zh','zh-hant']}
snowflake={'type':'string','pattern':'^[1-9][0-9]*$','description':'Canonical uint64 Discord snowflake; never convert to a JavaScript number.'}
time={'type':'string','format':'date-time'}
https={'type':'string','format':'uri','maxLength':2048,'description':'HTTPS URL without userinfo, query or fragment.'}
fields={'languages':{**arr(lang),'minItems':1,'maxItems':5,'uniqueItems':True},'localizations':{'type':'object','additionalProperties':ref('LocalizedText'),'maxProperties':5},'public_url':https,'resource_version':{'type':'string','pattern':'^[1-9][0-9]*$','description':'Nonzero uint64 decimal string; bound to its published resource location.'},'resource_download_url':https,'health_check_url':https}
schemas={
 'LocalizedText':obj({'name':{'type':'string','maxLength':120},'description':{'type':'string','maxLength':1000}},['name','description']),
 'ServerFields':obj(fields,fields),
 'ServerPatch':{**obj(fields),'minProperties':1},
 'Health':obj({'status':{'type':'string','enum':['unknown','healthy','unhealthy']},'consecutive_failures':{'type':'integer','minimum':0},'consecutive_successes':{'type':'integer','minimum':0},'checked_at':nullable(time)},['status','consecutive_failures','consecutive_successes','checked_at']),
 'Server':obj({**fields,'id':id_schema,'owner_discord_id':snowflake,'maintenance_starts_at':nullable(time),'crowded':boolean,'new':boolean,'new_expires_at':nullable(time),'health':ref('Health'),'created_at':time,'updated_at':time,'disabled':boolean,'erased':boolean,'contact_history':arr(obj({'discord_user_id':snowflake,'at':time},['discord_user_id','at']))},[*fields,'id','owner_discord_id','maintenance_starts_at','crowded','new','new_expires_at','health','created_at','updated_at','disabled']),
 'ServerView':obj({'server':ref('Server'),'client_state':{'type':'integer','enum':[1,2,3,5]},'manual_maintenance_active':{**boolean,'readOnly':True}},['server','client_state','manual_maintenance_active']),
 'RoleChange':obj({'role':{'type':'string','enum':['pv_owner','server_owner','none']}},['role']),
 'OwnerChange':obj({'discord_user_id':snowflake},['discord_user_id']),
 'Toggle':obj({'enabled':boolean},['enabled']),
 'Maintenance':{'oneOf':[obj({'starts_at':nullable(time)},['starts_at']),obj({'enabled':boolean},['enabled'])],'description':'A full RFC3339 date/time schedules indefinite maintenance; null clears. enabled=true starts now; false clears. Specify exactly one selector.'},
 'NewGrant':obj({'enabled':boolean,'expiration_mode':{'type':'string','enum':['none','default','at'],'default':'none'},'expires_at':nullable(time)},['enabled']),
 'HealthPolicy':obj({'interval_seconds':{'type':'integer','minimum':1,'maximum':86400,'default':30},'timeout_seconds':{'type':'integer','minimum':1,'maximum':300,'default':5},'failure_threshold':{'type':'integer','minimum':1,'maximum':100,'default':2},'recovery_threshold':{'type':'integer','minimum':1,'maximum':100,'default':2}},['interval_seconds','timeout_seconds','failure_threshold','recovery_threshold']),
 'Settings':obj({'language_order':{**arr(lang),'uniqueItems':True},'server_order':{'type':'object','additionalProperties':{**arr(id_schema),'uniqueItems':True}},'preferred_servers':{'type':'object','additionalProperties':id_schema},'fallback_server_id':nullable(id_schema),'default_new_ttl_seconds':nullable({'type':'integer','minimum':1,'maximum':315360000}),'health':ref('HealthPolicy')},['language_order','server_order','preferred_servers','fallback_server_id','default_new_ttl_seconds','health']),
 'Me':obj({'discord_user_id':snowflake,'role':{'type':'string','enum':['none','server_owner','pv_owner']},'can_register_servers':boolean,'can_manage_platform':boolean},['discord_user_id','role','can_register_servers','can_manage_platform']),
 'Disabled':obj({'id':id_schema,'disabled':{'const':True}},['id','disabled']),
 'Principal':obj({'discord_user_id':snowflake,'role':{'type':'string','enum':['none','server_owner','pv_owner']}},['discord_user_id','role']),
 'Catalog':obj({'app_srv_list':arr(obj({'srv_id':id_schema,'state':{'type':'integer','enum':[1,2,3,5]}},['srv_id','state'])),'app_srv_name_list':arr(obj({'srv_id':id_schema,'lang':lang,'name':string,'desc':string},['srv_id','lang','name','desc'])),'client_option':arr(obj({'key':{'const':'recommend_server'},'val':id_schema},['key','val'])),'recommended_server_id':nullable(id_schema)},['app_srv_list','app_srv_name_list','client_option','recommended_server_id']),
 'Error':obj({'error':obj({'code':string,'message':string},['code','message'])},['error'])
}
actor={'name':'X-Discord-User-ID','in':'header','required':True,'schema':snowflake,'description':'Actor asserted by trusted Natara from the authenticated Discord interaction.'}
match={'name':'If-Match','in':'header','required':True,'schema':{'type':'string','pattern':'^"[1-9][0-9]*"$'},'description':'Quoted configuration revision from a preceding read.'}
key={'name':'Idempotency-Key','in':'header','required':True,'schema':{'type':'string','pattern':'^[A-Za-z0-9_-]{1,128}$'},'description':'Stable per-mutation operation ID; preserve exact JSON bytes on retries. Receipts retained seven days.'}
paths={}
def operation(method,path,summary,response,request=None,pv=False,catalog=False):
 params=[] if catalog else [actor]
 if '{id}' in path: params.append({'name':'id','in':'path','required':True,'schema':id_schema})
 if '{discord_id}' in path:params.append({'name':'discord_id','in':'path','required':True,'schema':snowflake})
 if catalog:params.append({'name':'language','in':'query','schema':string,'description':'Native client language; unknown/missing uses configured group order and fallback preference.'})
 if method!='get':params += [match,key]
 envelope=obj({'data':response,'revision':integer},['data','revision'])
 replies={'200':{'description':'Success; data and configuration revision. A mutation replay returns its original snapshot.','headers':{'ETag':{'schema':string,'description':'Quoted configuration revision.'},'Idempotency-Replayed':{'schema':{'type':'string','enum':['true']},'description':'Present on a cached mutation reply.'}},'content':{'application/json':{'schema':envelope}}}}
 for code,desc in [(400,'Invalid JSON/header'),(403,'Service/actor forbidden'),(404,'Not found'),(409,'Policy or idempotency conflict'),(412,'Revision conflict'),(413,'Request too large'),(415,'Use JSON'),(422,'Validation failed'),(428,'If-Match required'),(503,'Temporarily unavailable')]:
  if method=='get' and code in [412,413,415,428]:continue
  replies[str(code)]={'description':desc,'content':{'application/json':{'schema':ref('Error')}}}
 item={'summary':summary,'operationId':method+'_'+path.strip('/').replace('/','_').replace('{','').replace('}',''),'description':('PV Owner only. ' if pv else '')+('Requires manage or catalog certificate scope; actor not required.' if catalog else 'Requires manage certificate scope and an authorized Discord actor. Mutations require revision and durable operation ID.'),'security':[{'mutualTLS':[]}],'parameters':params,'responses':replies}
 if request is not None:item['requestBody']={'required':True,'content':{'application/json':{'schema':request}}}
 paths.setdefault('/internal/natara/v1'+path,{})[method]=item
operation('get','/me','Read actor permissions',ref('Me'))
operation('get','/principals','List elevated identities',{'type':'object','additionalProperties':{'type':'string','enum':['pv_owner','server_owner']}},pv=True)
operation('put','/principals/{discord_id}','Elevate or demote an identity',ref('Principal'),ref('RoleChange'),pv=True)
operation('get','/servers','List accessible server records, including disabled',arr(ref('ServerView')))
operation('post','/servers','Register a server owned by the actor',ref('ServerView'),ref('ServerFields'))
operation('get','/servers/{id}','Read an owned server',ref('ServerView'))
operation('patch','/servers/{id}','Update owner-editable fields',ref('ServerView'),ref('ServerPatch'))
operation('delete','/servers/{id}','Disable an owned server',ref('Disabled'),obj({}))
operation('put','/servers/{id}/disabled','Disable or re-enable an owned server',{'oneOf':[ref('Disabled'),ref('ServerView')]},obj({'disabled':boolean},['disabled']))
operation('put','/servers/{id}/owner','Reassign ownership',ref('ServerView'),ref('OwnerChange'),pv=True)
operation('put','/servers/{id}/maintenance','Schedule, start or clear manual maintenance',ref('ServerView'),ref('Maintenance'))
operation('put','/servers/{id}/crowded','Set popularity designation',ref('ServerView'),ref('Toggle'),pv=True)
operation('put','/servers/{id}/new','Grant, renew or clear New',ref('ServerView'),ref('NewGrant'),pv=True)
operation('get','/settings','Read platform settings',ref('Settings'),pv=True)
operation('put','/settings','Replace platform settings',ref('Settings'),ref('Settings'),pv=True)
operation('get','/catalog','Project ordered client server list',ref('Catalog'),catalog=True)
# Player APIs share service authentication but have their own transaction receipts,
# not the registry's global If-Match revision.
pvid={'type':'integer','minimum':1,'maximum':4294967295}
external={'type':'object','description':'Reserved for future partner API integration; current responses contain no external operations.'}
request_summary=obj({'id':string,'pvid':pvid,'kind':{'enum':['export','deletion']},'created_at':time,'pv_status':{'enum':['pending','completed','deleted']},'external':{**arr(external),'maxItems':0}},['id','pvid','kind','created_at','pv_status','external'])
schemas['PlayerRequest']=request_summary
schemas['PlayerStatistics']=obj({'joined_at':time,'account_age_days':{'type':'integer','minimum':0},'discord_linked_at':nullable(time),'discord_linked_days':nullable({'type':'integer','minimum':0}),'tracking_since':nullable(time),'days_adventuring':{'type':'integer','minimum':0},'last_login_at':nullable(time),'previous_login_at':nullable(time),'seconds_since_previous_login':nullable({'type':'integer','minimum':0}),'worlds_visited':{'type':'integer','minimum':0},'world_history_since_creation':boolean,'world_timeline':arr(obj({'server_id':id_schema,'first_at':time,'last_at':time},['server_id','first_at','last_at']))},['joined_at','account_age_days','discord_linked_at','discord_linked_days','tracking_since','days_adventuring','last_login_at','previous_login_at','seconds_since_previous_login','worlds_visited','world_history_since_creation','world_timeline'])
schemas['PlayerSummary']=obj({'pvid':pvid,'discord_user_id':snowflake,'profile_url':{'type':'string','format':'uri','minLength':1,'description':'Public local-copy or shared default image URL; never empty on success.'},'frozen':boolean,'resume_at':nullable(time),'support_contact':string,'display_name':string,'discord_display_name':string,'display_name_override':nullable(string),'statistics':ref('PlayerStatistics')},['pvid','discord_user_id','profile_url','frozen','resume_at','support_contact'])
def player_op(method,path,summary,response,request=None,admin=False,receipt=True):
 params=[actor]
 for name,schema in [('pvid',pvid),('request_id',string),('server_id',id_schema)]:
  if '{'+name+'}' in path:params.append({'name':name,'in':'path','required':True,'schema':schema})
 if method!='get' and receipt:params.append(key)
 item={'summary':summary,'description':('Administrative authorization required. ' if admin else 'Own linked Discord identity, or own retained requests after deletion. ')+'No registry If-Match header. See player-services.md.','security':[{'mutualTLS':[]}],'parameters':params,'responses':{'200':{'description':'Success; original command receipt may contain an earlier progress snapshot.','content':{'application/json':{'schema':obj({'data':response},['data'])}}}}}
 for code in [400,403,404,409,413,415,422,503]:item['responses'][str(code)]={'description':'Request refused or unavailable; see player-services.md.'}
 if request is not None:item['requestBody']={'required':True,'content':{'application/json':{'schema':request}}}
 paths.setdefault('/internal/natara/v1/players/'+path,{})[method]=item
player_op('get','me','Read linked player summary',ref('PlayerSummary'))
nickname={'type':'string','minLength':1,'maxLength':64,'description':'Trimmed Unicode nickname, maximum 254 UTF-8 bytes; no control, formatting, or replacement characters. Full Unicode case-folded NFC key must be unique.'}
name_result=obj({'nickname':string,'display_name':string,'nickname_confirmed':boolean},['nickname','display_name','nickname_confirmed'])
player_op('put','me/display-name','Assign nickname with normal content filtering (legacy route)',name_result,obj({'display_name':nickname},['display_name']))
player_op('post','me/nickname/availability','Check a nickname against normal filters and existing claims',obj({'nickname':string,'available':boolean},['nickname','available']),obj({'nickname':nickname},['nickname']))
player_op('put','me/nickname','Assign a Natara-reviewed nickname',name_result,obj({'nickname':nickname,'approval':obj({'decision_id':{'type':'string','pattern':'^[A-Za-z0-9_-]{1,128}$'},'model':{'type':'string','minLength':1,'maxLength':64},'policy_version':{'type':'string','minLength':1,'maxLength':64}},['decision_id','model','policy_version'])},['nickname','approval']))
paths['/internal/natara/v1/players/me/nickname']['put']['description'] += ' Requires BOTH manage and nickname_approve certificate scopes. Bypasses only the combined bad-word substring filter; exact reserved names, format and atomic uniqueness always apply. Natara must obtain its approval before calling. This endpoint does not call an LLM.'
player_op('post','me/revoke','Sign out all devices',obj({'revoked':boolean},['revoked']),obj({}))
player_op('post','me/requests','Request PV export or deletion',ref('PlayerRequest'),{'oneOf':[obj({'kind':{'const':'export'}},['kind']),obj({'kind':{'const':'deletion'},'confirm_pvid':pvid},['kind','confirm_pvid'])]})
player_op('get','me/requests','List owned retained requests',arr(ref('PlayerRequest')))
player_op('get','me/requests/{request_id}','Read owned request progress',ref('PlayerRequest'))
player_op('get','me/requests/{request_id}/export','Retrieve owned PV export',{'type':'object','description':'PV identity/profile/history and base64 PNG; excludes credentials.'})
player_op('get','me/requests/{request_id}/signed-export','Retrieve stored signed PV export',obj({'protected':string,'payload':string,'signature':string},['protected','payload','signature']))
player_op('put','me/photo','Explicitly refresh the copied Discord photo',obj({'profile_url':{'type':'string','format':'uri','minLength':1,'description':'Public local-copy or shared default image URL; never empty on success.'}},['profile_url']),obj({'avatar_hash':{'type':'string','description':'Fresh global Discord avatar hash, or explicit empty string to copy the default Discord avatar. Existing copy is retained on failure.'}},['avatar_hash']),receipt=False)
player_op('put','{pvid}/freeze','Freeze or unfreeze account, preserving vs_token',obj({'pvid':pvid,'frozen':boolean,'resume_at':nullable(time)},['pvid','frozen','resume_at']),obj({'frozen':boolean,'resume_at':nullable(time)},['frozen']),admin=True)

world_context=obj({
 'pvid':pvid,'world_id':id_schema,'vip_exp':{'type':'integer','minimum':0},
 'platform_manda_allowed':boolean,
 'friend_vip':{'type':'object','additionalProperties':{'type':'integer','minimum':0},'description':'World-visible friend VIP experience by PVID. Omitted only when omit_friends is true.'}
},['pvid','world_id','vip_exp','platform_manda_allowed'])
paths['/internal/accounts/v1/resolve-player-context']={'post':{'summary':'Resolve player identity and world context for one operation','description':'Private mTLS identity with validate scope only; manage/catalog scope alone grants no access. No Discord actor header. Do not cache successes across revocation.','security':[{'mutualTLS':[]}],'requestBody':{'required':True,'content':{'application/json':{'schema':{'oneOf':[obj({'pvid':pvid,'otp':{'type':'string','minLength':1,'maxLength':255},'omit_friends':boolean},['pvid','otp']),obj({'pvid':pvid,'session':{'type':'string','pattern':'^[0-9a-f]{64}$'},'operation':{'const':'/card_handler/RankUpEquipment'},'omit_friends':boolean},['pvid','session','operation'])]}}}},'responses':{'200':{'description':'Current credential accepted; includes effective display name and PV photo URL.','content':{'application/json':{'schema':obj({'valid':{'const':True},'pvid':pvid,'display_name':string,'profile_url':{'type':'string','format':'uri','minLength':1,'description':'Public local-copy or shared default image URL; never empty on success.'},'world_context':world_context},['valid','pvid','display_name','profile_url','world_context'])}}},'401':{'description':'Wrong, expired, revoked, frozen or deleted credential.','content':{'application/json':{'schema':obj({'valid':{'const':False}},['valid'])}}},'403':{'description':'Certificate lacks validate scope.'},'400':{'description':'Invalid request JSON.'},'503':{'description':'Authority unavailable; fail closed.'}}}}


# Worker queue uses its own certificate scope, without a Discord actor header.
schemas['NotificationPreferences']=obj({'account_notices':boolean,'entry_notices':boolean,'maintenance_reminders':boolean,'server_ids':{**arr(id_schema),'maxItems':100,'uniqueItems':True}})
schemas['Health']['properties']['incident']={'type':'integer','minimum':0,'description':'Stable health-outage counter for incident deduplication.'}
player_op('get','me/notifications','Read notification consent',ref('NotificationPreferences'))
player_op('put','me/notifications','Replace notification consent; all omitted flags are false',ref('NotificationPreferences'),ref('NotificationPreferences'))
for suffix,body,response in [
 ('authorize',obj({'id':{**string,'minLength':43,'maxLength':43}},['id']),{'oneOf':[obj({'allowed':{'const':False}},['allowed']),obj({'allowed':{'const':True},'payload':{'type':'object','additionalProperties':string},'created_at':time,'expires_at':time},['allowed','payload','created_at','expires_at'])]}),
]:
 paths['/internal/natara/v1/notifications/'+suffix]={'post':{'summary':'Authorize a queued DM by PV notice ID','description':'Requires notifications mTLS scope; manage/catalog alone are insufficient. No actor or idempotency header. Default delivery TTL five minutes. Consumers must check expires_at and lease_until before sending.','security':[{'mutualTLS':[]}],'requestBody':{'required':True,'content':{'application/json':{'schema':body}}},'responses':{'200':{'description':'Success','content':{'application/json':{'schema':response}}},'400':{'description':'Malformed request'},'403':{'description':'Certificate scope required'},'503':{'description':'Authority unavailable'}}}}


# Implemented contract revisions: removed routes stay unpublished on regeneration.
for removed in ['/internal/natara/v1/players/me/display-name','/internal/natara/v1/players/me/requests/{request_id}/signed-export']:
 paths.pop(removed, None)
paths.update({'/internal/natara/v1/servers/{id}': {'get': {'summary': 'Read an owned server',
                                              'operationId': 'get_servers_id',
                                              'description': 'Requires manage certificate scope and an '
                                                             'authorized Discord actor. Mutations require '
                                                             'revision and durable operation ID.',
                                              'security': [{'mutualTLS': []}],
                                              'parameters': [{'name': 'X-Discord-User-ID',
                                                              'in': 'header',
                                                              'required': True,
                                                              'schema': {'type': 'string',
                                                                         'pattern': '^[1-9][0-9]*$',
                                                                         'description': 'Canonical uint64 '
                                                                                        'Discord snowflake; '
                                                                                        'never convert to a '
                                                                                        'JavaScript number.'},
                                                              'description': 'Actor asserted by trusted '
                                                                             'Natara from the authenticated '
                                                                             'Discord interaction.'},
                                                             {'name': 'id',
                                                              'in': 'path',
                                                              'required': True,
                                                              'schema': {'type': 'integer',
                                                                         'minimum': 1,
                                                                         'maximum': 2147483647}}],
                                              'responses': {'200': {'description': 'Success; data and '
                                                                                   'configuration revision. '
                                                                                   'A mutation replay '
                                                                                   'returns its original '
                                                                                   'snapshot.',
                                                                    'headers': {'ETag': {'schema': {'type': 'string'},
                                                                                         'description': 'Quoted '
                                                                                                        'configuration '
                                                                                                        'revision.'},
                                                                                'Idempotency-Replayed': {'schema': {'type': 'string',
                                                                                                                    'enum': ['true']},
                                                                                                         'description': 'Present '
                                                                                                                        'on '
                                                                                                                        'a '
                                                                                                                        'cached '
                                                                                                                        'mutation '
                                                                                                                        'reply.'}},
                                                                    'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                'properties': {'data': {'$ref': '#/components/schemas/ServerView'},
                                                                                                                               'revision': {'type': 'integer',
                                                                                                                                            'minimum': 1}},
                                                                                                                'required': ['data',
                                                                                                                             'revision'],
                                                                                                                'additionalProperties': False}}}},
                                                            '400': {'description': 'Invalid JSON/header',
                                                                    'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                            '403': {'description': 'Service/actor forbidden',
                                                                    'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                            '404': {'description': 'Not found',
                                                                    'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                            '409': {'description': 'Policy or idempotency '
                                                                                   'conflict',
                                                                    'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                            '422': {'description': 'Validation failed',
                                                                    'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                            '503': {'description': 'Temporarily unavailable',
                                                                    'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}}}},
                                      'patch': {'summary': 'Update owner-editable fields',
                                                'operationId': 'patch_servers_id',
                                                'description': 'Requires manage certificate scope and an '
                                                               'authorized Discord actor. Mutations require '
                                                               'revision and durable operation ID.',
                                                'security': [{'mutualTLS': []}],
                                                'parameters': [{'name': 'X-Discord-User-ID',
                                                                'in': 'header',
                                                                'required': True,
                                                                'schema': {'type': 'string',
                                                                           'pattern': '^[1-9][0-9]*$',
                                                                           'description': 'Canonical uint64 '
                                                                                          'Discord '
                                                                                          'snowflake; never '
                                                                                          'convert to a '
                                                                                          'JavaScript '
                                                                                          'number.'},
                                                                'description': 'Actor asserted by trusted '
                                                                               'Natara from the '
                                                                               'authenticated Discord '
                                                                               'interaction.'},
                                                               {'name': 'id',
                                                                'in': 'path',
                                                                'required': True,
                                                                'schema': {'type': 'integer',
                                                                           'minimum': 1,
                                                                           'maximum': 2147483647}},
                                                               {'name': 'If-Match',
                                                                'in': 'header',
                                                                'required': True,
                                                                'schema': {'type': 'string',
                                                                           'pattern': '^"[1-9][0-9]*"$'},
                                                                'description': 'Quoted configuration '
                                                                               'revision from a preceding '
                                                                               'read.'},
                                                               {'name': 'Idempotency-Key',
                                                                'in': 'header',
                                                                'required': True,
                                                                'schema': {'type': 'string',
                                                                           'pattern': '^[A-Za-z0-9_-]{1,128}$'},
                                                                'description': 'Stable per-mutation '
                                                                               'operation ID; preserve exact '
                                                                               'JSON bytes on retries. '
                                                                               'Receipts retained seven '
                                                                               'days.'}],
                                                'responses': {'200': {'description': 'Success; data and '
                                                                                     'configuration '
                                                                                     'revision. A mutation '
                                                                                     'replay returns its '
                                                                                     'original snapshot.',
                                                                      'headers': {'ETag': {'schema': {'type': 'string'},
                                                                                           'description': 'Quoted '
                                                                                                          'configuration '
                                                                                                          'revision.'},
                                                                                  'Idempotency-Replayed': {'schema': {'type': 'string',
                                                                                                                      'enum': ['true']},
                                                                                                           'description': 'Present '
                                                                                                                          'on '
                                                                                                                          'a '
                                                                                                                          'cached '
                                                                                                                          'mutation '
                                                                                                                          'reply.'}},
                                                                      'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                  'properties': {'data': {'$ref': '#/components/schemas/ServerView'},
                                                                                                                                 'revision': {'type': 'integer',
                                                                                                                                              'minimum': 1}},
                                                                                                                  'required': ['data',
                                                                                                                               'revision'],
                                                                                                                  'additionalProperties': False}}}},
                                                              '400': {'description': 'Invalid JSON/header',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '403': {'description': 'Service/actor '
                                                                                     'forbidden',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '404': {'description': 'Not found',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '409': {'description': 'Policy or idempotency '
                                                                                     'conflict',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '412': {'description': 'Revision conflict',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '413': {'description': 'Request too large',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '415': {'description': 'Use JSON',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '422': {'description': 'Validation failed',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '428': {'description': 'If-Match required',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}},
                                                              '503': {'description': 'Temporarily '
                                                                                     'unavailable',
                                                                      'content': {'application/json': {'schema': {'$ref': '#/components/schemas/Error'}}}}},
                                                'requestBody': {'required': True,
                                                                'content': {'application/json': {'schema': {'$ref': '#/components/schemas/ServerPatch'}}}}}},
 '/internal/natara/v1/players/me/requests': {'post': {'summary': 'Request PV export or deletion',
                                                      'description': 'Own linked Discord identity, or own '
                                                                     'retained requests after deletion. No '
                                                                     'registry If-Match header. See '
                                                                     'player-services.md.',
                                                      'security': [{'mutualTLS': []}],
                                                      'parameters': [{'name': 'X-Discord-User-ID',
                                                                      'in': 'header',
                                                                      'required': True,
                                                                      'schema': {'type': 'string',
                                                                                 'pattern': '^[1-9][0-9]*$',
                                                                                 'description': 'Canonical '
                                                                                                'uint64 '
                                                                                                'Discord '
                                                                                                'snowflake; '
                                                                                                'never '
                                                                                                'convert to '
                                                                                                'a '
                                                                                                'JavaScript '
                                                                                                'number.'},
                                                                      'description': 'Actor asserted by '
                                                                                     'trusted Natara from '
                                                                                     'the authenticated '
                                                                                     'Discord interaction.'},
                                                                     {'name': 'Idempotency-Key',
                                                                      'in': 'header',
                                                                      'required': True,
                                                                      'schema': {'type': 'string',
                                                                                 'pattern': '^[A-Za-z0-9_-]{1,128}$'},
                                                                      'description': 'Stable per-mutation '
                                                                                     'operation ID; preserve '
                                                                                     'exact JSON bytes on '
                                                                                     'retries. Receipts '
                                                                                     'retained seven days.'}],
                                                      'responses': {'200': {'description': 'Success; '
                                                                                           'original command '
                                                                                           'receipt may '
                                                                                           'contain an '
                                                                                           'earlier progress '
                                                                                           'snapshot.',
                                                                            'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                        'properties': {'data': {'$ref': '#/components/schemas/PlayerRequest'}},
                                                                                                                        'required': ['data'],
                                                                                                                        'additionalProperties': False}}}},
                                                                    '400': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '403': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '404': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '409': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '413': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '415': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '422': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'},
                                                                    '503': {'description': 'Request refused '
                                                                                           'or unavailable; '
                                                                                           'see '
                                                                                           'player-services.md.'}},
                                                      'requestBody': {'required': True,
                                                                      'content': {'application/json': {'schema': {'oneOf': [{'type': 'object',
                                                                                                                             'properties': {'kind': {'const': 'export'}},
                                                                                                                             'required': ['kind'],
                                                                                                                             'additionalProperties': False},
                                                                                                                            {'type': 'object',
                                                                                                                             'properties': {'kind': {'const': 'deletion'},
                                                                                                                                            'confirm_pvid': {'type': 'integer',
                                                                                                                                                             'minimum': 1,
                                                                                                                                                             'maximum': 4294967295}},
                                                                                                                             'required': ['kind',
                                                                                                                                          'confirm_pvid'],
                                                                                                                             'additionalProperties': False}]}}}}}},
 '/internal/natara/v1/players/me/requests/{request_id}/export': {'get': {'summary': 'Download the signed '
                                                                                    'readable PV export',
                                                                         'description': 'Own linked Discord '
                                                                                        'identity, or own '
                                                                                        'retained requests '
                                                                                        'after deletion. No '
                                                                                        'registry If-Match '
                                                                                        'header. See '
                                                                                        'player-services.md.',
                                                                         'security': [{'mutualTLS': []}],
                                                                         'parameters': [{'name': 'X-Discord-User-ID',
                                                                                         'in': 'header',
                                                                                         'required': True,
                                                                                         'schema': {'type': 'string',
                                                                                                    'pattern': '^[1-9][0-9]*$',
                                                                                                    'description': 'Canonical '
                                                                                                                   'uint64 '
                                                                                                                   'Discord '
                                                                                                                   'snowflake; '
                                                                                                                   'never '
                                                                                                                   'convert '
                                                                                                                   'to '
                                                                                                                   'a '
                                                                                                                   'JavaScript '
                                                                                                                   'number.'},
                                                                                         'description': 'Actor '
                                                                                                        'asserted '
                                                                                                        'by '
                                                                                                        'trusted '
                                                                                                        'Natara '
                                                                                                        'from '
                                                                                                        'the '
                                                                                                        'authenticated '
                                                                                                        'Discord '
                                                                                                        'interaction.'},
                                                                                        {'name': 'request_id',
                                                                                         'in': 'path',
                                                                                         'required': True,
                                                                                         'schema': {'type': 'string'}}],
                                                                         'responses': {'200': {'description': 'Stored '
                                                                                                              'signed '
                                                                                                              'export '
                                                                                                              'package; '
                                                                                                              'data.payload '
                                                                                                              'contains '
                                                                                                              'the '
                                                                                                              'readable '
                                                                                                              'PV '
                                                                                                              'snapshot.',
                                                                                               'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                                           'properties': {'data': {'type': 'object',
                                                                                                                                                                   'properties': {'protected': {'type': 'string'},
                                                                                                                                                                                  'payload': {'description': 'Readable '
                                                                                                                                                                                                             'JSON '
                                                                                                                                                                                                             'export '
                                                                                                                                                                                                             'object '
                                                                                                                                                                                                             'for '
                                                                                                                                                                                                             'new '
                                                                                                                                                                                                             'packages; '
                                                                                                                                                                                                             'Base64url '
                                                                                                                                                                                                             'string '
                                                                                                                                                                                                             'in '
                                                                                                                                                                                                             'historical '
                                                                                                                                                                                                             'packages. '
                                                                                                                                                                                                             'Preserve '
                                                                                                                                                                                                             'object '
                                                                                                                                                                                                             'field '
                                                                                                                                                                                                             'order '
                                                                                                                                                                                                             'and '
                                                                                                                                                                                                             'numeric '
                                                                                                                                                                                                             'precision.',
                                                                                                                                                                                              'oneOf': [{'type': 'object'},
                                                                                                                                                                                                        {'type': 'string'}]},
                                                                                                                                                                                  'signature': {'type': 'string'}},
                                                                                                                                                                   'required': ['protected',
                                                                                                                                                                                'payload',
                                                                                                                                                                                'signature'],
                                                                                                                                                                   'additionalProperties': False}},
                                                                                                                                           'required': ['data'],
                                                                                                                                           'additionalProperties': False}}}},
                                                                                       '400': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'},
                                                                                       '403': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'},
                                                                                       '404': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'},
                                                                                       '409': {'description': 'export_signature_unavailable: '
                                                                                                              'historical '
                                                                                                              'snapshot '
                                                                                                              'was '
                                                                                                              'not '
                                                                                                              'signed; '
                                                                                                              'create '
                                                                                                              'a '
                                                                                                              'new '
                                                                                                              'export.'},
                                                                                       '413': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'},
                                                                                       '415': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'},
                                                                                       '422': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'},
                                                                                       '503': {'description': 'Request '
                                                                                                              'refused '
                                                                                                              'or '
                                                                                                              'unavailable; '
                                                                                                              'see '
                                                                                                              'player-services.md.'}}}},
 '/internal/natara/v1/policies/privacy': {'get': {'summary': 'Get the privacy policy page link',
                                                  'operationId': 'get_policy_privacy',
                                                  'description': 'Requires manage or catalog certificate '
                                                                 'scope; no Discord actor, registry revision '
                                                                 'or idempotency key. Resolves the shared '
                                                                 'DISCOVERY_FILE URL on every read, even in '
                                                                 'maintenance. Returns a link, not page HTML '
                                                                 'or a legal acceptance record.',
                                                  'security': [{'mutualTLS': []}],
                                                  'parameters': [{'name': 'language',
                                                                  'in': 'query',
                                                                  'required': False,
                                                                  'description': 'Optional page locale. en, '
                                                                                 'ko, ja, zh-CN, zh-TW; '
                                                                                 'native zh and zh-hant '
                                                                                 'aliases also work. Empty '
                                                                                 'or unknown values select '
                                                                                 'en. This selects a '
                                                                                 'configured URL, not a '
                                                                                 'guarantee that its content '
                                                                                 'has been translated.',
                                                                  'schema': {'type': 'string',
                                                                             'maxLength': 32}}],
                                                  'responses': {'200': {'description': 'Configured policy '
                                                                                       'link; Cache-Control: '
                                                                                       'no-store. No ETag or '
                                                                                       'registry revision.',
                                                                        'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                    'required': ['data'],
                                                                                                                    'additionalProperties': False,
                                                                                                                    'properties': {'data': {'type': 'object',
                                                                                                                                            'required': ['url',
                                                                                                                                                         'language'],
                                                                                                                                            'additionalProperties': False,
                                                                                                                                            'properties': {'url': {'type': 'string',
                                                                                                                                                                   'format': 'uri'},
                                                                                                                                                           'language': {'type': 'string',
                                                                                                                                                                        'enum': ['en',
                                                                                                                                                                                 'ko',
                                                                                                                                                                                 'ja',
                                                                                                                                                                                 'zh-CN',
                                                                                                                                                                                 'zh-TW']}}}}},
                                                                                                         'example': {'data': {'url': 'https://accounts.example.invalid/policies/en/privacy.html',
                                                                                                                              'language': 'en'}}}}},
                                                                '400': {'description': 'invalid_query: '
                                                                                       'unknown query key, '
                                                                                       'duplicate language, '
                                                                                       'malformed query or '
                                                                                       'language longer than '
                                                                                       '32 characters.'},
                                                                '403': {'description': 'untrusted_service: '
                                                                                       'missing verified '
                                                                                       'mTLS identity with '
                                                                                       'manage or catalog '
                                                                                       'scope.'},
                                                                '405': {'description': 'method_not_allowed: '
                                                                                       'GET only; Allow: '
                                                                                       'GET.'},
                                                                '503': {'description': 'policy_unavailable: '
                                                                                       'discovery '
                                                                                       'configuration '
                                                                                       'unavailable, policy '
                                                                                       'URL missing/invalid '
                                                                                       'or param_format not '
                                                                                       'empty. No template '
                                                                                       'fallback.'}}}},
 '/internal/natara/v1/policies/terms': {'get': {'summary': 'Get the terms of service page link',
                                                'operationId': 'get_policy_terms',
                                                'description': 'Requires manage or catalog certificate '
                                                               'scope; no Discord actor, registry revision '
                                                               'or idempotency key. Resolves the shared '
                                                               'DISCOVERY_FILE URL on every read, even in '
                                                               'maintenance. Returns a link, not page HTML '
                                                               'or a legal acceptance record.',
                                                'security': [{'mutualTLS': []}],
                                                'parameters': [{'name': 'language',
                                                                'in': 'query',
                                                                'required': False,
                                                                'description': 'Optional page locale. en, '
                                                                               'ko, ja, zh-CN, zh-TW; native '
                                                                               'zh and zh-hant aliases also '
                                                                               'work. Empty or unknown '
                                                                               'values select en. This '
                                                                               'selects a configured URL, '
                                                                               'not a guarantee that its '
                                                                               'content has been translated.',
                                                                'schema': {'type': 'string',
                                                                           'maxLength': 32}}],
                                                'responses': {'200': {'description': 'Configured policy '
                                                                                     'link; Cache-Control: '
                                                                                     'no-store. No ETag or '
                                                                                     'registry revision.',
                                                                      'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                  'required': ['data'],
                                                                                                                  'additionalProperties': False,
                                                                                                                  'properties': {'data': {'type': 'object',
                                                                                                                                          'required': ['url',
                                                                                                                                                       'language'],
                                                                                                                                          'additionalProperties': False,
                                                                                                                                          'properties': {'url': {'type': 'string',
                                                                                                                                                                 'format': 'uri'},
                                                                                                                                                         'language': {'type': 'string',
                                                                                                                                                                      'enum': ['en',
                                                                                                                                                                               'ko',
                                                                                                                                                                               'ja',
                                                                                                                                                                               'zh-CN',
                                                                                                                                                                               'zh-TW']}}}}},
                                                                                                       'example': {'data': {'url': 'https://accounts.example.invalid/policies/en/terms.html',
                                                                                                                            'language': 'en'}}}}},
                                                              '400': {'description': 'invalid_query: unknown '
                                                                                     'query key, duplicate '
                                                                                     'language, malformed '
                                                                                     'query or language '
                                                                                     'longer than 32 '
                                                                                     'characters.'},
                                                              '403': {'description': 'untrusted_service: '
                                                                                     'missing verified mTLS '
                                                                                     'identity with manage '
                                                                                     'or catalog scope.'},
                                                              '405': {'description': 'method_not_allowed: '
                                                                                     'GET only; Allow: GET.'},
                                                              '503': {'description': 'policy_unavailable: '
                                                                                     'discovery '
                                                                                     'configuration '
                                                                                     'unavailable, policy '
                                                                                     'URL missing/invalid or '
                                                                                     'param_format not '
                                                                                     'empty. No template '
                                                                                     'fallback.'}}}},
 '/internal/natara/v1/account/login-url': {'get': {'summary': 'Get the account sign-in page link',
                                                   'operationId': 'get_account_login_url',
                                                   'description': 'Requires manage or catalog certificate '
                                                                  'scope; no Discord actor, registry '
                                                                  'revision or idempotency key. Reads '
                                                                  'email_login.address from DISCOVERY_FILE '
                                                                  'on each request and substitutes the '
                                                                  'selected locale. Does not append native '
                                                                  'param_format, mint OAuth state, create a '
                                                                  'login session, or authorize guest '
                                                                  'linking. Works in maintenance.',
                                                   'security': [{'mutualTLS': []}],
                                                   'parameters': [{'name': 'language',
                                                                   'in': 'query',
                                                                   'required': False,
                                                                   'description': 'Optional page locale. en, '
                                                                                  'ko, ja, zh-CN, zh-TW; '
                                                                                  'native zh and zh-hant '
                                                                                  'aliases also work. Empty '
                                                                                  'or unknown values select '
                                                                                  'en. This selects a '
                                                                                  'configured URL, not a '
                                                                                  'guarantee that its '
                                                                                  'content has been '
                                                                                  'translated.',
                                                                   'schema': {'type': 'string',
                                                                              'maxLength': 32}}],
                                                   'responses': {'200': {'description': 'Configured '
                                                                                        'standalone sign-in '
                                                                                        'page link; '
                                                                                        'Cache-Control: '
                                                                                        'no-store. No ETag '
                                                                                        'or registry '
                                                                                        'revision.',
                                                                         'content': {'application/json': {'schema': {'type': 'object',
                                                                                                                     'required': ['data'],
                                                                                                                     'additionalProperties': False,
                                                                                                                     'properties': {'data': {'type': 'object',
                                                                                                                                             'required': ['url',
                                                                                                                                                          'language'],
                                                                                                                                             'additionalProperties': False,
                                                                                                                                             'properties': {'url': {'type': 'string',
                                                                                                                                                                    'format': 'uri'},
                                                                                                                                                            'language': {'type': 'string',
                                                                                                                                                                         'enum': ['en',
                                                                                                                                                                                  'ko',
                                                                                                                                                                                  'ja',
                                                                                                                                                                                  'zh-CN',
                                                                                                                                                                                  'zh-TW']}}}}},
                                                                                                          'example': {'data': {'url': 'https://accounts.example.invalid/en/login.html',
                                                                                                                               'language': 'en'}}}}},
                                                                 '400': {'description': 'invalid_query: '
                                                                                        'unknown query key, '
                                                                                        'duplicate language, '
                                                                                        'malformed query or '
                                                                                        'language longer '
                                                                                        'than 32 '
                                                                                        'characters.'},
                                                                 '403': {'description': 'untrusted_service: '
                                                                                        'missing verified '
                                                                                        'mTLS identity with '
                                                                                        'manage or catalog '
                                                                                        'scope.'},
                                                                 '405': {'description': 'method_not_allowed: '
                                                                                        'GET only; Allow: '
                                                                                        'GET.'},
                                                                 '503': {'description': 'login_url_unavailable: '
                                                                                        'discovery '
                                                                                        'configuration '
                                                                                        'unavailable, or '
                                                                                        'email_login entry '
                                                                                        'missing/invalid. No '
                                                                                        'hardcoded host '
                                                                                        'fallback.'}}}}})

# Operator agreement is platform policy, independent of client discovery URLs.
schemas['OperatorAgreement']=obj({'url':https,'version':{'type':'string','minLength':1,'maxLength':128},'sha256':{'type':'string','pattern':'^[a-f0-9]{64}$'}},['url','version','sha256'])
schemas['AgreementAcceptance']=obj({**schemas['OperatorAgreement']['properties'],'owner_discord_id':snowflake,'accepted_at':time},['url','version','sha256','owner_discord_id','accepted_at'])
schemas['Settings']['properties']['operator_agreement']=nullable(ref('OperatorAgreement'))
schemas['Settings']['required'].append('operator_agreement')
schemas['Server']['properties']['agreement_acceptance']=nullable(ref('AgreementAcceptance'))
schemas['Server']['required'].append('agreement_acceptance')
schemas['ServerView']['properties']['operator_agreement_accepted']={**boolean,'readOnly':True}
schemas['ServerView']['required'].append('operator_agreement_accepted')
operation('put','/servers/{id}/operator-agreement','Current owner explicitly accepts the current operator agreement',ref('ServerView'),obj({'version':string,'sha256':{'type':'string','pattern':'^[a-f0-9]{64}$'},'accepted':{'const':True}},['version','sha256','accepted']))
operation('get','/operator-agreement','Read the configured operator agreement link, version and digest',ref('OperatorAgreement'),catalog=True)
paths['/internal/natara/v1/operator-agreement']['get']['parameters']=[]
paths['/internal/natara/v1/operator-agreement']['get']['description']='Requires manage or catalog certificate scope. No actor or query parameters. Returns 503 operator_agreement_unavailable until configured.'

# Game identity activation requires the current accepting owner, not scope alone.
validator=paths['/internal/accounts/v1/resolve-player-context']['post']
validator['description']='Private mTLS game identity with validate scope and operator-provisioned server/owner binding. Current owner must have accepted the current agreement. Checked at TLS establishment and every request, including keep-alive. No Discord actor header. Do not cache successful validations.'
validator['responses']['403']['description']='validation_scope_required or validator_inactive: service identity has no current authorization. New inactive connections are refused during TLS; existing connections receive HTTP 403. No player metadata returned.'

# Optional owner-managed destinations; PATCH merges keys and null clears a key.
world_url={'type':'string','minLength':1,'maxLength':2048,'pattern':'^https?://','description':'Absolute HTTP(S) browser URL without userinfo; query/fragment allowed. Optional {locale} selects en/ko/ja/zh-CN/zh-TW. Never put account credentials in these URLs.'}
world_keys=['notice','community','tip','help_desk','customer_service']
schemas['WorldWebLinks']=obj({k:world_url for k in world_keys})
schemas['WorldWebLinksPatch']=obj({k:nullable(world_url) for k in world_keys})
for flag in ('supports_export','supports_deletion'):
 for schema in ('ServerFields','ServerPatch','Server'):
  schemas[schema]['properties'][flag]=boolean
 schemas['Server']['required'].append(flag)
schemas['ServerFields']['properties']['web_links']=nullable(ref('WorldWebLinks'))
schemas['Server']['properties']['web_links']=ref('WorldWebLinks')
schemas['ServerPatch']['properties']['web_links']=ref('WorldWebLinksPatch')

chat_url={'type':'string','pattern':'^ws://[a-zA-Z0-9.-]+(:[0-9]{1,5})?(/[a-zA-Z0-9._~/-]*)?$','maxLength':127,'description':'PV owner or approved world destination on PATCH. Trusted WebSocket host with optional port 1-65535 and path. Client sends its transport token.'}
chat_keys=['new_chat','guild_chat','chat_whole']
schemas['ChatURLs']=obj({k:chat_url for k in chat_keys})
schemas['ChatURLsPatch']=obj({k:nullable(chat_url) for k in chat_keys})
for schema in ('ServerFields','Server'):
 schemas[schema]['properties']['chat_urls']=ref('ChatURLs')
schemas['ServerPatch']['properties']['chat_urls']=ref('ChatURLsPatch')

# Shared game UI/Natara preference storage.
option_ids=['do_not_disturb','temple_detect','hot_deal','time_limit_event','friend_request','msg_receive','gvg_register','gvg_defense','gvg_offense','gvg_result']
schemas['GameNotificationOption']=obj({'id':{'type':'string','enum':option_ids},'is_active':{'type':'integer','enum':[0,1]}},['id','is_active'])
schemas['GameNotificationPreferences']=obj({'options':arr(ref('GameNotificationOption')),'discord_linked':{'const':True},'delivery_implemented':{'const':True}},['options','discord_linked','delivery_implemented'])
schemas['PreferredWorld']=obj({'server_id':nullable(id_schema)},['server_id'])
player_op('get','me/preferred-world','Read the linked player’s preferred world (null means automatic)',ref('PreferredWorld'))
player_op('put','me/preferred-world','Choose an available world or send null to restore automatic selection',ref('PreferredWorld'),ref('PreferredWorld'))
player_op('get','me/game-notifications','Read the linked account game notification preferences',ref('GameNotificationPreferences'))
player_op('patch','me/game-notifications','Patch the same game preferences edited by the native client',ref('GameNotificationPreferences'),{'oneOf':[
 obj({'options':nullable({**arr(ref('GameNotificationOption')),'maxItems':10}),'server_id':id_schema},['options']),
 obj({'global_do_not_disturb':boolean},['global_do_not_disturb'])
]})

# The native UI and Chat share player settings. A DM failure also mutes
# subsequent personal notices, independently of the selected game world.
prefs=schemas['GameNotificationPreferences']
prefs['properties'].update({
 'global_do_not_disturb':boolean,
 'visited_server_ids':arr(id_schema),
 'world_overrides':{'type':'object','additionalProperties':arr(ref('GameNotificationOption'))}
})
prefs['required']=list(prefs['properties'])
options_path=paths['/internal/natara/v1/players/me/game-notifications']
for op in options_path.values():
 op['description']='Linked player only. Defaults and sparse overrides by visited world. Global mute suppresses all personal notices. See game-notification-preferences.md.'
paths['/internal/natara/v1/notifications/dm-unavailable']={'post':{
 'summary': 'Report Discord DM failure 50007 for an authorized personal notification',
 'description': 'Requires notifications mTLS scope. PV derives the linked player from the notice ID and activates global mute. Stale reports return applied=false.',
 'security':[{'mutualTLS':[]}],
 'requestBody':{'required':True,'content':{'application/json':{'schema':obj({'id':{'type':'string','minLength':43,'maxLength':43}},['id'])}}},
 'responses':{
  '200':{'description':'Report processed','content':{'application/json':{'schema':{'type':'object','properties':{'applied':boolean},'required':['applied']}}}},
  '400':{'description':'Malformed request'},'403':{'description':'Certificate scope required'},'503':{'description':'Authority unavailable'}
 }
}}

doc={'openapi':'3.1.0','info':{'title':'Platform-V Internal Management and Account Validation','version':'1.0.0','description':'Private mTLS control API. Not the legacy PV public API. See natara-api.md for role, retry, health, TLS and bot integration requirements.'},'servers':[{'url':'https://accounts:8091'}],'paths':paths,'components':{'securitySchemes':{'mutualTLS':{'type':'mutualTLS','description':'TLS 1.3 hybrid P-384 + ML-KEM-1024. Exact certificate URI SAN scopes are enforced in addition to chain trust.'}},'schemas':schemas}}
# Catch dangling local references before writing the contract.
def check(value):
 if isinstance(value,dict):
  if '$ref' in value:assert value['$ref'].split('/')[-1] in schemas,value['$ref']
  for v in value.values():check(v)
 elif isinstance(value,list):
  for v in value:check(v)
check(doc)
(root/'docs/natara-openapi.json').write_text(json.dumps(doc,indent=2)+'\n',encoding='utf-8',newline='\n')
print(f'Generated {len(paths)} paths, {sum(map(len,paths.values()))} operations; all schema references resolve.')
