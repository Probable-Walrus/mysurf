#include <sourcemod>
#include <sdktools>
#include <cstrike>
#include <shavit/core>
#include <shavit/zones>
#include <shavit/replay-playback>

#pragma semicolon 1
#pragma newdecls required

public Plugin myinfo = { name = "localsurf", author = "MySurf", description = "KSF feel for a local surf server", version = "1.0" };

ConVar gCV_Limit, gCV_Speed, gCV_Cooldown, gCV_AirAccelerate, gCV_AutoBhop;
int gI_Hops[MAXPLAYERS + 1];
float gF_LastHop[MAXPLAYERS + 1];
float gF_InStart[MAXPLAYERS + 1];
bool gB_Cut[MAXPLAYERS + 1];
bool gB_Joined[MAXPLAYERS + 1];
float gF_Was[MAXPLAYERS + 1][3];
bool gB_Ground[MAXPLAYERS + 1];
float gF_Landed[MAXPLAYERS + 1];
float gF_Levelled[MAXPLAYERS + 1];
int gI_Teleported[MAXPLAYERS + 1];
int gI_StageWas[MAXPLAYERS + 1];
ArrayList gH_OnTheWay;

public void OnPluginStart()
{
	gCV_Limit = CreateConVar("localsurf_bhop_limit", "4", "Hops in a row in a start zone before speed is cut. 0 = no limit", _, true, 0.0);
	gCV_Speed = CreateConVar("localsurf_bhop_speed", "270", "Speed after too many hops, in units per second", _, true, 0.0);
	gCV_Cooldown = CreateConVar("localsurf_bhop_cooldown", "0.5", "Seconds on the ground without a jump until the count starts again", _, true, 0.0);
	gCV_AirAccelerate = CreateConVar("localsurf_airaccelerate", "150", "Air acceleration in every style", _, true, 1.0);
	gCV_AutoBhop = CreateConVar("localsurf_autobhop", "1", "Hold jump to keep hopping", _, true, 0.0, true, 1.0);
	gCV_AirAccelerate.AddChangeHook(OnStyleValueChanged);
	gCV_AutoBhop.AddChangeHook(OnStyleValueChanged);

	RegServerCmd("localsurf_apply", Command_Apply, "Reads the app's settings again");
	RegServerCmd("localsurf_map_values", Command_MapValues);

	HookEvent("player_jump", Event_Jump);
	HookEvent("player_spawn", Event_Spawn);
	HookUserMessage(GetUserMessageId("VGUIMenu"), Message_Menu, true);
	AddCommandListener(Command_Stage, "sm_s");
	AddCommandListener(Command_Stage, "sm_stage");
	AddCommandListener(Command_Restart, "sm_r");
	AddCommandListener(Command_Restart, "sm_restart");
	RegConsoleCmd("sm_stuck", Command_Stuck, "Back to the start of your stage");
	AddCommandListener(Command_Help, "sm_help");
}

// The app's settings come after the game's, SourceMod's and every plugin's, and before plugins are told that configs are done.
// A map's own values win over those. The app sends localsurf_apply after changing a setting while the server runs.
public void OnAutoConfigsBuffered()
{
	ServerCommand("localsurf_apply");
}

Action Command_Apply(int args)
{
	ServerCommand("exec surf_launcher_base.cfg; exec surf_launcher.cfg; localsurf_map_values");
	return Plugin_Handled;
}

Action Command_MapValues(int args)
{
	char path[PLATFORM_MAX_PATH], map[PLATFORM_MAX_PATH], key[128], value[128];
	BuildPath(Path_SM, path, sizeof(path), "configs/shavit-mapfixes.cfg");
	GetLowercaseMapName(map);
	KeyValues kv = new KeyValues("shavit-mapfixes");
	if (kv.ImportFromFile(path) && kv.JumpToKey(map) && kv.GotoFirstSubKey(false))
		do
		{
			kv.GetSectionName(key, sizeof(key));
			kv.GetString(NULL_STRING, value, sizeof(value));
			ConVar cvar = FindConVar(key);
			if (cvar != null)
				cvar.SetString(value, true, true);
		} while (kv.GotoNextKey(false));
	delete kv;
	return Plugin_Handled;
}

public void Shavit_OnStyleConfigLoaded(int styles)
{
	ApplyStyleValues();
}

void OnStyleValueChanged(ConVar convar, const char[] oldValue, const char[] newValue)
{
	ApplyStyleValues();
}

void ApplyStyleValues()
{
	if (GetFeatureStatus(FeatureType_Native, "Shavit_SetStyleSettingFloat") != FeatureStatus_Available)
		return;
	int styles = Shavit_GetStyleCount();
	for (int i = 0; i < styles; i++)
	{
		Shavit_SetStyleSettingFloat(i, "airaccelerate", gCV_AirAccelerate.FloatValue);
		Shavit_SetStyleSettingBool(i, "autobhop", gCV_AutoBhop.BoolValue);
	}
	// The game predicts movement itself, so it has to know too.
	char value[16];
	gCV_AirAccelerate.GetString(value, sizeof(value));
	ConVar air = FindConVar("sv_airaccelerate");
	for (int i = 1; i <= MaxClients; i++)
		if (IsClientInGame(i) && !IsFakeClient(i))
			air.ReplicateToClient(i, value);
}

public void OnClientPutInServer(int client)
{
	gI_Hops[client] = 0;
	gF_LastHop[client] = 0.0;
	gF_InStart[client] = -1.0;
	gB_Cut[client] = false;
	gB_Joined[client] = false;
	gF_Levelled[client] = 0.0;
	gI_Teleported[client] = -100;
	if (!IsFakeClient(client))
		CreateTimer(0.5, Timer_Join, GetClientUserId(client), TIMER_FLAG_NO_MAPCHANGE);
}

Action Timer_Join(Handle timer, int userid)
{
	int client = GetClientOfUserId(userid);
	if (client == 0 || !IsClientInGame(client) || gB_Joined[client])
		return Plugin_Stop;
	gB_Joined[client] = true;
	if (GetClientTeam(client) <= CS_TEAM_SPECTATOR)
		FakeClientCommand(client, "jointeam %d", CS_TEAM_CT);
	return Plugin_Stop;
}

Action Message_Menu(UserMsg id, BfRead msg, const int[] players, int count, bool reliable, bool init)
{
	char name[32];
	msg.ReadString(name, sizeof(name));
	bool joining = count == 1 && !gB_Joined[players[0]];
	if (StrEqual(name, "info") || StrContains(name, "class_") == 0 || (joining && StrEqual(name, "team")))
		return Plugin_Handled;
	return Plugin_Continue;
}

// The server is on the home network's address, because the game can't join 127.0.0.1. Someone on this PC comes from that
// same address; anyone else is turned away.
public bool OnClientConnect(int client, char[] rejectmsg, int maxlen)
{
	char from[32], own[32];
	FindConVar("ip").GetString(own, sizeof(own));
	if (IsFakeClient(client) || !GetClientIP(client, from, sizeof(from)) || StrEqual(from, own) || StrContains(from, "127.") == 0 || StrEqual(from, "loopback"))
		return true;
	strcopy(rejectmsg, maxlen, "This server is private");
	LogMessage("Turned away a player from %s, this server is %s", from, own);
	return false;
}

// Only this PC can connect, so whoever plays owns the server. Needed for !zones.
public void OnClientPostAdminCheck(int client)
{
	if (!IsFakeClient(client))
		SetUserFlagBits(client, ADMFLAG_ROOT);
}

// The game hands out a knife and a pistol after this event. !knife, !usp and !glock give them back.
void Event_Spawn(Event event, const char[] name, bool dontBroadcast)
{
	RequestFrame(Frame_TakeWeapons, event.GetInt("userid"));
}

void Frame_TakeWeapons(int userid)
{
	int client = GetClientOfUserId(userid);
	if (client == 0 || !IsClientInGame(client) || !IsPlayerAlive(client) || IsFakeClient(client))
		return;
	for (int slot = 0; slot < 5; slot++)
	{
		int weapon;
		while ((weapon = GetPlayerWeaponSlot(client, slot)) != -1)
		{
			RemovePlayerItem(client, weapon);
			RemoveEntity(weapon);
		}
	}
}

public Action CS_OnTerminateRound(float &delay, CSRoundEndReason &reason)
{
	return Plugin_Handled;
}

Action Command_Stage(int client, const char[] command, int args)
{
	if (client == 0 || args > 0)
		return Plugin_Continue;
	GoToStageStart(client);
	return Plugin_Stop;
}

Action Command_Restart(int client, const char[] command, int args)
{
	if (client == 0 || Shavit_GetClientTrack(client) == Track_Main)
		return Plugin_Continue;
	FakeClientCommand(client, "sm_main");
	return Plugin_Stop;
}

Action Command_Stuck(int client, int args)
{
	if (client != 0)
		GoToStageStart(client);
	return Plugin_Handled;
}

void GoToStageStart(int client)
{
	if (!IsPlayerAlive(client))
	{
		FakeClientCommand(client, "sm_r");
		return;
	}
	int track = Shavit_GetClientTrack(client);
	if (track != Track_Main)
	{
		Shavit_RestartTimer(client, track, true);
		return;
	}
	if (Shavit_GetStageCount(Track_Main) < 2)
	{
		Shavit_PrintToChat(client, "This map has no stages. Use !r to go back to the start.");
		return;
	}
	int stage = Shavit_GetClientLastStage(client);
	if (stage < 1)
		stage = 1;
	if (Shavit_GetTimerStatus(client) == Timer_Running && stage > 1)
		FakeClientCommand(client, "sm_back");
	else if (stage > 1)
		FakeClientCommand(client, "sm_s %d", stage);
	else
		Shavit_RestartTimer(client, Track_Main, true);
}

// ---- Pre-hop limit. Only before a run starts: during a run speed is never touched, so the stage zones you pass don't count.

bool InStart(int client)
{
	int stage;
	if (Shavit_InsideZone(client, Zone_Start, Shavit_GetClientTrack(client)))
		return true;
	return Shavit_IsOnlyStageMode(client) && Shavit_InsideZoneStage(client, stage) && stage == Shavit_GetClientLastStage(client);
}

void Event_Jump(Event event, const char[] name, bool dontBroadcast)
{
	int client = GetClientOfUserId(event.GetInt("userid"));
	if (client == 0 || gCV_Limit.IntValue == 0 || Shavit_IsReplayEntity(client))
		return;
	float now = GetGameTime();
	if (now - gF_InStart[client] > 0.1) // not InStart: for a moment after landing the timer says they aren't in the zone
		return;
	if ((gB_Ground[client] && now - gF_Landed[client] >= gCV_Cooldown.FloatValue) || now - gF_LastHop[client] >= 3.0)
		gI_Hops[client] = 0;
	gF_LastHop[client] = now;
	if (++gI_Hops[client] <= gCV_Limit.IntValue)
		return;
	gB_Cut[client] = true;
}

public void OnPlayerRunCmdPost(int client, int buttons, int impulse, const float vel[3], const float angles[3], int weapon, int subtype, int cmdnum, int tickcount, int seed, const int mouse[2])
{
	Moved(client);
	if (!IsFakeClient(client))
	{
		LevelView(client, angles);
		StandStill(client);
	}
	if (InStart(client))
		gF_InStart[client] = GetGameTime();
	if (!gB_Cut[client])
		return;
	gB_Cut[client] = false;
	float v[3];
	GetEntPropVector(client, Prop_Data, "m_vecAbsVelocity", v);
	float speed = SquareRoot(v[0] * v[0] + v[1] * v[1]), most = gCV_Speed.FloatValue;
	if (speed <= most)
		return;
	v[0] *= most / speed;
	v[1] *= most / speed;
	TeleportEntity(client, NULL_VECTOR, NULL_VECTOR, v);
	PrintToChat(client, "Pre-hop limit (%d) reached", gCV_Limit.IntValue);
}

// ---- A teleport keeps your speed. Fail a stage holding jump and you hopped out of its start with all of it, and the
// game tilts the view by the speed of the fall on landing: 30 degrees after a failed stage.
//
// So a teleport leaves you standing when it ends in the start of the map, in the stage you were in, or in a stage whose
// zone limits speed (the timer only saw to that while you were in the air). With a flat floor right below you are put
// on it: no landing. A teleport into any other stage is left alone.

#define FLOOR_BELOW 512.0

void Moved(int client)
{
	float origin[3];
	GetClientAbsOrigin(client, origin);
	bool ground = GetEntPropEnt(client, Prop_Send, "m_hGroundEntity") != -1;
	if (ground && !gB_Ground[client])
		gF_Landed[client] = GetGameTime();
	if (GetVectorDistance(origin, gF_Was[client]) > 200.0) // more than a tick at any speed
		gI_Teleported[client] = GetGameTickCount();
	gF_Was[client] = origin;
	gB_Ground[client] = ground;
}

void StandStill(int client)
{
	int stage, limits;
	if (GetGameTickCount() - gI_Teleported[client] > 8 || !IsPlayerAlive(client))
	{
		gI_StageWas[client] = Shavit_GetClientLastStage(client);
		return;
	}
	if (!Shavit_InsideZone(client, Zone_Start, Shavit_GetClientTrack(client)))
	{
		if (!Shavit_InsideZoneStage(client, stage, limits))
			return;
		if (stage != gI_StageWas[client] && !(limits & ZSLF_LimitSpeed))
			return;
	}
	gI_Teleported[client] = -100;
	float origin[3], rest[3], still[3];
	GetClientAbsOrigin(client, origin);
	if (GetEntPropEnt(client, Prop_Send, "m_hGroundEntity") != -1 || !FloorBelow(client, origin, rest))
	{
		TeleportEntity(client, NULL_VECTOR, NULL_VECTOR, still);
		return;
	}
	TeleportEntity(client, rest, NULL_VECTOR, still);
	SetEntPropFloat(client, Prop_Send, "m_flFallVelocity", 0.0);
	gF_Was[client] = rest;
}

// A flat floor right below, if no trigger lies on the way down that wouldn't be touched from the floor, such as the
// teleport over the bottom of a pit.
bool FloorBelow(int client, const float origin[3], float rest[3])
{
	float mins[3], maxs[3], below[3], normal[3];
	GetClientMins(client, mins);
	GetClientMaxs(client, maxs);
	below = origin;
	below[2] -= FLOOR_BELOW;
	TR_TraceHullFilter(origin, below, mins, maxs, MASK_PLAYERSOLID, NotAPlayer);
	if (!TR_DidHit() || TR_StartSolid())
		return false;
	TR_GetPlaneNormal(null, normal);
	if (normal[2] < 0.99)
		return false;
	TR_GetEndPosition(rest);
	if (gH_OnTheWay == null)
		gH_OnTheWay = new ArrayList();
	gH_OnTheWay.Clear();
	TR_EnumerateEntitiesHull(origin, rest, mins, maxs, PARTITION_TRIGGER_EDICTS, Trigger_OnTheWay);
	TR_EnumerateEntitiesHull(rest, rest, mins, maxs, PARTITION_TRIGGER_EDICTS, Trigger_AtTheFloor);
	return gH_OnTheWay.Length == 0;
}

bool NotAPlayer(int entity, int mask)
{
	return entity == 0 || entity > MaxClients;
}

bool Trigger_OnTheWay(int entity)
{
	TR_ClipCurrentRayToEntity(MASK_ALL, entity);
	if (TR_DidHit())
		gH_OnTheWay.Push(entity);
	return true;
}

bool Trigger_AtTheFloor(int entity)
{
	TR_ClipCurrentRayToEntity(MASK_ALL, entity);
	int at = gH_OnTheWay.FindValue(entity);
	if (TR_DidHit() && at != -1)
		gH_OnTheWay.Erase(at);
	return true;
}

// ---- A view rolled to one side stays that way, because the mouse only turns and nods. The game can leave one behind after
// the player has watched someone through their eyes, so it is put straight.

void LevelView(int client, const float angles[3])
{
	float now = GetGameTime();
	if (FloatAbs(angles[2]) < 0.1 || now < gF_Levelled[client])
		return;
	if (!IsPlayerAlive(client) && GetEntProp(client, Prop_Send, "m_iObserverMode") == 4) // through someone's eyes: not theirs to turn
		return;
	gF_Levelled[client] = now + 1.0;
	float level[3];
	level[0] = angles[0];
	level[1] = angles[1];
	TeleportEntity(client, NULL_VECTOR, level, NULL_VECTOR);
	LogMessage("Put a view straight that was rolled by %.1f degrees (%s)", angles[2], IsPlayerAlive(client) ? "playing" : "watching");
}

char gS_Help[][] = {
	"MySurf commands (1 of 2)\n \n!r  start of the map\n!s  start of your stage\n!s 3  go to stage 3\n!b 1  go to bonus 1\n!hud  what the screen shows\n!line  path of the WR or your best run\n!wr  times on this map\n!analytics  save runs: on or off\n ",
	"MySurf commands (2 of 2)\n \n!specbot  watch the WR or your own runs\n!wrbot  watch the WR\n!spec  watch, then !r to play again\n!saveloc  save this spot (practice)\n!tele  back to the saved spot\n!nc  fly through the map (practice)\n!zones  make or change timer zones\n!knife !usp !glock  get a weapon\n "
};

Action Command_Help(int client, const char[] command, int args)
{
	if (client == 0)
		return Plugin_Continue;
	ShowHelp(client, 0);
	return Plugin_Stop;
}

void ShowHelp(int client, int page)
{
	Panel panel = new Panel();
	panel.DrawText(gS_Help[page]);
	panel.CurrentKey = 1;
	panel.DrawItem(page == 0 ? "More" : "Back");
	panel.CurrentKey = 10;
	panel.DrawItem("Close", ITEMDRAW_CONTROL);
	panel.Send(client, page == 0 ? Panel_Help : Panel_HelpMore, MENU_TIME_FOREVER);
	delete panel;
}

int Panel_Help(Menu menu, MenuAction action, int client, int key)
{
	if (action == MenuAction_Select && key == 1)
		ShowHelp(client, 1);
	return 0;
}

int Panel_HelpMore(Menu menu, MenuAction action, int client, int key)
{
	if (action == MenuAction_Select && key == 1)
		ShowHelp(client, 0);
	return 0;
}
