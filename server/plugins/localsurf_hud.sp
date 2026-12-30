#include <sourcemod>
#include <clientprefs>
#include <shavit/core>
#include <shavit/zones>
#include <shavit/wr>
#include <shavit/rankings>
#include <shavit/replay-playback>

#pragma semicolon 1
#pragma newdecls required

public Plugin myinfo = { name = "localsurf HUD", author = "MySurf", description = "KSF-style HUD", version = "1.0" };

#define HIDE_CENTER 1
#define HIDE_BEST 2
#define SPEED_3D 4
#define HIDE_MAP 8

UserMsg gM_Hint, gM_KeyHint;
Cookie gH_Cookie;
int gI_Options[MAXPLAYERS + 1];
char gS_Note[MAXPLAYERS + 1][96];
float gF_NoteUntil[MAXPLAYERS + 1];
bool gB_Finished[MAXPLAYERS + 1];
float gF_Finish[MAXPLAYERS + 1];
char gS_Map[PLATFORM_MAX_PATH];

public void OnPluginStart()
{
	gM_Hint = GetUserMessageId("HintText");
	gM_KeyHint = GetUserMessageId("KeyHintText");
	gH_Cookie = new Cookie("localsurf_hud", "HUD choices", CookieAccess_Protected);
	RegConsoleCmd("sm_hud", Command_Hud, "Choose what the HUD shows");
	CreateTimer(0.1, Timer_Center, _, TIMER_REPEAT);
	CreateTimer(1.0, Timer_Side, _, TIMER_REPEAT);
}

public void OnMapStart()
{
	GetCurrentMap(gS_Map, sizeof(gS_Map));
	ConVar sound = FindConVar("sv_hudhint_sound"); // the box would click ten times a second
	if (sound != null)
		sound.BoolValue = false;
}

public void OnClientPutInServer(int client)
{
	if (AreClientCookiesCached(client))
		OnClientCookiesCached(client);
	else
		gI_Options[client] = 0;
	gF_NoteUntil[client] = 0.0;
	gB_Finished[client] = false;
}

public void OnClientCookiesCached(int client)
{
	char value[8];
	gH_Cookie.Get(client, value, sizeof(value));
	gI_Options[client] = StringToInt(value);
}

void Note(int client, float seconds, const char[] format, any ...)
{
	VFormat(gS_Note[client], sizeof(gS_Note[]), format, 4);
	gF_NoteUntil[client] = GetGameTime() + seconds;
	gB_Finished[client] = false;
}

public void Shavit_OnReachNextStage(int client, int track, int startStage, int endStage)
{
	if (!Shavit_IsOnlyStageMode(client))
		Compare(client, track, endStage, Shavit_GetClientTime(client), "Stage");
}

public void Shavit_OnReachNextCP(int client, int track, int checkpoint, float time)
{
	Compare(client, track, checkpoint, time, "Checkpoint");
}

void Compare(int client, int track, int number, float time, const char[] what)
{
	if (Shavit_IsPracticeMode(client) || Shavit_GetTimerStatus(client) != Timer_Running)
		return;
	float best = Shavit_GetStageCPPB(client, track, Shavit_GetBhopStyle(client), number);
	if (best > 0.0)
	{
		char diff[24];
		Difference(time - best, diff, sizeof(diff));
		Note(client, 3.0, "%s %d  (%s)", what, number, diff);
	}
	else
		Note(client, 2.0, "%s %d", what, number);
}

public void Shavit_OnFinish(int client, int style, float time, int jumps, int strafes, float sync, int track, float oldtime, float perfs, float avgvel, float maxvel, float startvel, float endvel, int timestamp)
{
	char what[24];
	if (track == Track_Main)
		strcopy(what, sizeof(what), "Map");
	else
		Format(what, sizeof(what), "Bonus %d", track);
	FinishNote(client, what, time, oldtime, 8.0);
}

public void Shavit_OnFinishStage(int client, int track, int style, int stage, float time, float oldtime, int jumps, int strafes, float sync, float perfs, float avgvel, float maxvel, float startvel, float endvel, int timestamp)
{
	if (!Shavit_IsOnlyStageMode(client))
		return;
	char what[24];
	Format(what, sizeof(what), "Stage %d", stage);
	FinishNote(client, what, time, oldtime, 5.0);
}

void FinishNote(int client, const char[] what, float time, float old, float seconds)
{
	char diff[24];
	Difference(time - old, diff, sizeof(diff));
	if (old <= 0.0)
		Note(client, seconds, "%s Finished!", what);
	else if (time < old)
		Note(client, seconds, "%s Finished!  New Best (%s)", what, diff);
	else
		Note(client, seconds, "%s Finished  (%s)", what, diff);
	gB_Finished[client] = true;
	gF_Finish[client] = time;
}

public void Shavit_OnRestart(int client, int track, bool tostartzone)
{
	gF_NoteUntil[client] = 0.0;
}

Action Timer_Center(Handle timer)
{
	char text[256];
	for (int i = 1; i <= MaxClients; i++)
		if (IsClientInGame(i) && !IsFakeClient(i) && !(gI_Options[i] & HIDE_CENTER))
		{
			CenterText(i, text, sizeof(text));
			Send(i, gM_Hint, text);
		}
	return Plugin_Continue;
}

void CenterText(int client, char[] text, int size)
{
	int target = Watched(client);
	char time[24], zone[96];
	bool clock = true;
	if (Shavit_IsReplayEntity(target))
	{
		float at = Shavit_GetReplayBotStyle(target) < 0 ? 0.0 : Shavit_GetReplayTime(target);
		Clock(at > 0.0 ? at : 0.0, time, sizeof(time));
		int track = Shavit_GetReplayBotTrack(target), stage = Shavit_GetReplayBotCurrentStage(target);
		if (track > Track_Main)
			Format(zone, sizeof(zone), "Replay: Bonus %d", track);
		else if (Shavit_GetStageCount(Track_Main) > 1 && stage > 0)
			Format(zone, sizeof(zone), "Replay: Stage %d", stage);
		else
			strcopy(zone, sizeof(zone), "Replay");
	}
	else if (IsFakeClient(target) || !IsPlayerAlive(target))
	{
		strcopy(text, size, IsFakeClient(target) ? "No replay playing\nType !replay" : "Type !r to play");
		return;
	}
	else
	{
		TimerStatus status = Shavit_GetTimerStatus(target);
		bool note = gF_NoteUntil[target] > GetGameTime();
		if (note && gB_Finished[target])
			Clock(gF_Finish[target], time, sizeof(time));
		else if (status == Timer_Stopped || InStart(target))
			clock = false;
		else
			Clock(Shavit_IsOnlyStageMode(target) ? Shavit_GetClientStageTime(target) : Shavit_GetClientTime(target), time, sizeof(time));

		if (note)
			strcopy(zone, sizeof(zone), gS_Note[target]);
		else
			ZoneName(target, zone, sizeof(zone));
		if (status == Timer_Paused)
			StrCat(time, sizeof(time), " (paused)");
		else if (Shavit_IsPracticeMode(target))
			StrCat(zone, sizeof(zone), " - Practice");
	}

	float v[3];
	GetEntPropVector(target, Prop_Data, "m_vecAbsVelocity", v);
	if (!(gI_Options[client] & SPEED_3D))
		v[2] = 0.0;
	// The box is as tall as its text, so it keeps four or five lines and doesn't jump.
	Format(text, size, "%s%s%s[%s]\n \nSpeed: %d u/s", clock ? "Time: " : "", clock ? time : "", clock ? "\n \n" : "", zone, RoundToNearest(GetVectorLength(v)));
}

bool InStart(int client)
{
	int track = Shavit_GetClientTrack(client), stage;
	if (Shavit_InsideZone(client, Zone_Start, track))
		return true;
	return Shavit_IsOnlyStageMode(client) && Shavit_InsideZoneStage(client, stage) && stage == Shavit_GetClientLastStage(client);
}

void ZoneName(int client, char[] zone, int size)
{
	int track = Shavit_GetClientTrack(client), stage;
	bool start = Shavit_InsideZone(client, Zone_Start, track);
	if (track > Track_Main)
		Format(zone, size, start ? "Bonus %d Start Zone" : "Bonus %d", track);
	else if (start)
		strcopy(zone, size, "Map Start Zone");
	else if (Shavit_InsideZone(client, Zone_End, track))
		strcopy(zone, size, "Map End Zone");
	else if (Shavit_GetStageCount(Track_Main) > 1)
		Format(zone, size, Shavit_InsideZoneStage(client, stage) ? "Stage %d Start Zone" : "Stage %d", Stage(client));
	else if (!Shavit_ZoneExists(Zone_Start, Track_Main))
		strcopy(zone, size, "No Timer Zones");
	else
		strcopy(zone, size, "Linear Map");
}

int Stage(int client)
{
	int stage = Shavit_GetClientLastStage(client);
	return stage < 1 ? 1 : stage;
}

Action Timer_Side(Handle timer)
{
	char text[256];
	for (int i = 1; i <= MaxClients; i++)
		if (IsClientInGame(i) && !IsFakeClient(i) && (gI_Options[i] & (HIDE_MAP | HIDE_BEST)) != (HIDE_MAP | HIDE_BEST))
		{
			SideText(i, text, sizeof(text));
			Send(i, gM_KeyHint, text);
		}
	return Plugin_Continue;
}

void SideText(int client, char[] text, int size)
{
	int target = Watched(client);
	bool replay = Shavit_IsReplayEntity(target);
	int track = replay ? Shavit_GetReplayBotTrack(target) : Shavit_GetClientTrack(client);
	char best[24];
	if (gI_Options[client] & HIDE_MAP)
		text[0] = '\0';
	else
		Format(text, size, "Map: %s (Tier %d)\n", gS_Map, Shavit_GetMapTier(gS_Map));
	if (gI_Options[client] & HIDE_BEST)
		return;
	if (replay)
	{
		char name[MAX_NAME_LENGTH];
		Shavit_GetReplayCacheName(target, name, sizeof(name));
		Clock(Shavit_GetReplayCacheLength(target), best, sizeof(best));
		Format(text, size, "%s- Replay -\n%s\n%s", text, name, best);
		return;
	}
	if (track > Track_Main)
		Format(text, size, "%s- Bonus %d -\n", text, track);
	Best(Shavit_GetClientPB(client, 0, track), best, sizeof(best));
	Format(text, size, "%sPersonal Best: %s", text, best);
	if (track == Track_Main && Shavit_GetStageCount(Track_Main) > 1)
	{
		Best(Shavit_GetClientStagePB(client, 0, Stage(client)), best, sizeof(best));
		Format(text, size, "%s\n \n- Stage %d -\nPersonal Best: %s", text, Stage(client), best);
	}
}

Action Command_Hud(int client, int args)
{
	if (client != 0)
		ShowMenu(client);
	return Plugin_Handled;
}

void ShowMenu(int client)
{
	Menu menu = new Menu(Menu_Hud);
	menu.SetTitle("HUD\n ");
	menu.AddItem("1", gI_Options[client] & HIDE_CENTER ? "Time and speed: off" : "Time and speed: on");
	menu.AddItem("8", gI_Options[client] & HIDE_MAP ? "Map and tier: off" : "Map and tier: on");
	menu.AddItem("2", gI_Options[client] & HIDE_BEST ? "Best times: off" : "Best times: on");
	menu.AddItem("4", gI_Options[client] & SPEED_3D ? "Speed: including up and down" : "Speed: horizontal");
	menu.Display(client, MENU_TIME_FOREVER);
}

int Menu_Hud(Menu menu, MenuAction action, int client, int item)
{
	if (action == MenuAction_Select)
	{
		char value[8];
		menu.GetItem(item, value, sizeof(value));
		gI_Options[client] ^= StringToInt(value);
		IntToString(gI_Options[client], value, sizeof(value));
		gH_Cookie.Set(client, value);
		ShowMenu(client);
	}
	else if (action == MenuAction_End)
		delete menu;
	return 0;
}

int Watched(int client)
{
	if (IsPlayerAlive(client))
		return client;
	int mode = GetEntProp(client, Prop_Send, "m_iObserverMode"), target = GetEntPropEnt(client, Prop_Send, "m_hObserverTarget");
	return (mode == 4 || mode == 5) && target > 0 && target <= MaxClients && IsClientInGame(target) ? target : client;
}

// Not reliable on purpose: a lost one is replaced 0.1 seconds later, and reliable ones would pile up.
void Send(int client, UserMsg id, const char[] text)
{
	int to[1];
	to[0] = client;
	BfWrite msg = view_as<BfWrite>(StartMessageEx(id, to, 1, USERMSG_BLOCKHOOKS));
	if (msg == null)
		return;
	if (id == gM_KeyHint)
		msg.WriteByte(1);
	msg.WriteString(text);
	EndMessage();
}

// Minutes, seconds and hundredths, as on KSF. Rounded down, like a stopwatch.
void Clock(float time, char[] text, int size)
{
	int cs = RoundToFloor(time * 100.0 + 0.001), h = cs / 360000;
	if (h > 0)
		Format(text, size, "%d:%02d:%02d:%02d", h, cs / 6000 % 60, cs / 100 % 60, cs % 100);
	else
		Format(text, size, "%02d:%02d:%02d", cs / 6000, cs / 100 % 60, cs % 100);
}

void Best(float time, char[] text, int size)
{
	if (time > 0.0)
		Clock(time, text, size);
	else
		strcopy(text, size, "None");
}

void Difference(float diff, char[] text, int size)
{
	char clock[24];
	Clock(FloatAbs(diff), clock, sizeof(clock));
	Format(text, size, "%s%s", diff < 0.0 ? "-" : "+", clock);
}
