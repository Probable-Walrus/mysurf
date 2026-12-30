#include <sourcemod>
#include <sdktools>
#include <clientprefs>
#include <shavit/core>
#include <shavit/replay-playback>
#include <shavit/replay-recorder>
#include <shavit/replay-file>
#include <shavit/replay-stocks.sp>

#pragma semicolon 1
#pragma newdecls required

public Plugin myinfo = { name = "localsurf WR", author = "MySurf", description = "The best published run, as a bot and as a line", version = "1.0" };

#define BOT_NAME "WR Bot"

ConVar gCV_Enabled;
int gI_Bot[MAXPLAYERS + 1];
bool gB_Starting;
bool gB_Renaming;

#define LINE_OFF 0
#define LINE_WR 1
#define LINE_BEST 2

#define STEP 0.08
#define BEAM_LIFE 0.5  // the game counts these in tenths. It can't be told to forget one, so this is how long an old line stays
#define BEAMS_A_TICK 8 // the engine drops temporary things beyond 32 a tick, and the game has its own
#define LOST 500.0

enum struct Point
{
	float pos[3];
	float at;
	bool cut;
	bool jump;
	float until;
}

char gS_Colors[][] = { "Blue", "Yellow", "Green", "White" };
int gI_Colors[][4] = { { 90, 190, 255, 255 }, { 255, 205, 60, 255 }, { 80, 255, 120, 255 }, { 255, 255, 255, 255 } };
int gI_Ahead[] = { 1, 2, 5 };

Cookie gH_Cookie;
int gI_Beam;
int gI_Line[MAXPLAYERS + 1], gI_Color[MAXPLAYERS + 1], gI_Far[MAXPLAYERS + 1];
ArrayList gA_Path[MAXPLAYERS + 1];
int gI_Track[MAXPLAYERS + 1];
float gF_Retry[MAXPLAYERS + 1];
int gI_Near[MAXPLAYERS + 1];
float gF_Search[MAXPLAYERS + 1];

public void OnPluginStart()
{
	gCV_Enabled = CreateConVar("localsurf_wr", "1", "Use the best published run of a map", _, true, 0.0, true, 1.0);
	RegConsoleCmd("sm_wrbot", Command_Bot, "Watch the best published run of this map");
	RegConsoleCmd("sm_line", Command_Line, "Show the path of the best run");
	AddCommandListener(Command_Watch, "sm_specbot");
	gH_Cookie = new Cookie("localsurf_line", "Line choices", CookieAccess_Protected);
	HookUserMessage(GetUserMessageId("SayText2"), Message_Say, true);
}

public void OnMapStart()
{
	gI_Beam = PrecacheModel("sprites/laserbeam.vmt", true);
	for (int i = 1; i <= MaxClients; i++)
		Forget(i);
}

public void OnClientPutInServer(int client)
{
	gI_Line[client] = LINE_OFF;
	gI_Color[client] = 0;
	gI_Far[client] = 1;
	Forget(client);
	if (AreClientCookiesCached(client))
		OnClientCookiesCached(client);
}

#define WATCH_WR -1 // anything else is track * 256 + stage of the player's own best run

Action Command_Bot(int client, int args)
{
	if (client != 0)
		Watch(client, WATCH_WR);
	return Plugin_Handled;
}

bool BotsOn()
{
	ConVar bots = FindConVar("shavit_replay_bot_enabled");
	return bots != null && bots.BoolValue;
}

Action Command_Watch(int client, const char[] command, int args)
{
	if (client == 0)
		return Plugin_Continue;
	char path[PLATFORM_MAX_PATH], reason[192], text[64], info[16];
	Menu menu = new Menu(Menu_Watch);
	menu.SetTitle("Watch a run\n ");
	if (!BotsOn())
		menu.AddItem("", "Replay bot is off in MySurf's settings", ITEMDRAW_DISABLED);
	else
	{
		bool wr = FindRun(path, sizeof(path), reason, sizeof(reason));
		menu.AddItem("-1", wr ? "WR Bot" : "WR Bot (none for this map)", wr ? ITEMDRAW_DEFAULT : ITEMDRAW_DISABLED);
		int own = 0;
		for (int track = Track_Main; track <= Track_Bonus_Last; track++)
			for (int stage = 0; stage < (track == Track_Main ? MAX_STAGES : 1); stage++)
			{
				if (Shavit_GetReplayFrameCount(0, track, stage) <= 0)
					continue;
				char time[16];
				FormatSeconds(Shavit_GetReplayLength(0, track, stage), time, sizeof(time));
				if (track != Track_Main)
					Format(text, sizeof(text), "Your best: Bonus %d  %s", track, time);
				else if (stage == 0)
					Format(text, sizeof(text), "Your best: Map  %s", time);
				else
					Format(text, sizeof(text), "Your best: Stage %d  %s", stage, time);
				IntToString(track * 256 + stage, info, sizeof(info));
				menu.AddItem(info, text);
				own++;
			}
		if (own == 0)
			menu.AddItem("", "Your own runs show here once you finish one", ITEMDRAW_DISABLED);
	}
	menu.Display(client, MENU_TIME_FOREVER);
	return Plugin_Stop;
}

int Menu_Watch(Menu menu, MenuAction action, int client, int item)
{
	if (action == MenuAction_Select)
	{
		char info[16];
		menu.GetItem(item, info, sizeof(info));
		if (info[0] != 0)
			Watch(client, StringToInt(info));
	}
	else if (action == MenuAction_End)
		delete menu;
	return 0;
}

void Watch(int client, int what)
{
	char path[PLATFORM_MAX_PATH], reason[192];
	if (!BotsOn())
	{
		Shavit_PrintToChat(client, "Turn on Replay bot in MySurf's settings first.");
		return;
	}
	if (what == WATCH_WR && !FindRun(path, sizeof(path), reason, sizeof(reason)))
	{
		Shavit_PrintToChat(client, "%s", reason);
		return;
	}
	if (GetClientTeam(client) > 1)
		ChangeClientTeam(client, 1);
	int bot = GetClientFromSerial(gI_Bot[client]);
	if (what == WATCH_WR && bot != 0 && Shavit_IsReplayEntity(bot))
	{
		SetEntPropEnt(client, Prop_Send, "m_hObserverTarget", bot);
		return;
	}
	bool waiting = false;
	for (int i = 1; i <= MaxClients; i++)
		if (IsClientInGame(i) && IsFakeClient(i) && Shavit_IsReplayEntity(i) && Shavit_GetReplayStarter(i) == client)
		{
			KickClient(i);
			waiting = true;
		}
	gI_Bot[client] = 0;
	if (!waiting)
	{
		Start(client, what);
		return;
	}
	DataPack pack;
	CreateDataTimer(0.3, Timer_Start, pack, TIMER_FLAG_NO_MAPCHANGE); // the timer frees their place once the old bot has left
	pack.WriteCell(GetClientUserId(client));
	pack.WriteCell(what);
}

Action Timer_Start(Handle timer, DataPack pack)
{
	pack.Reset();
	int client = GetClientOfUserId(pack.ReadCell());
	if (client != 0 && IsClientInGame(client))
		Start(client, pack.ReadCell());
	return Plugin_Stop;
}

void Start(int client, int what)
{
	char path[PLATFORM_MAX_PATH], reason[192];
	int bot;
	if (what != WATCH_WR)
		bot = Shavit_StartReplay(0, what / 256, what % 256, -1.0, client, -1, Replay_Dynamic, true);
	else if (FindRun(path, sizeof(path), reason, sizeof(reason)))
	{
		gB_Starting = true;
		bot = Shavit_StartReplayFromFile(0, Track_Main, 0, -1.0, client, -1, Replay_Dynamic, true, path);
		gB_Starting = false;
		if (bot > 0)
		{
			gI_Bot[client] = GetClientSerial(bot);
			Name(bot);
		}
	}
	if (bot <= 0)
		Shavit_PrintToChat(client, "That run can't be shown right now. Try again in a moment.");
}

bool FindRun(char[] path, int size, char[] reason, int reasonSize)
{
	if (!gCV_Enabled.BoolValue)
	{
		strcopy(reason, reasonSize, "World records are off in MySurf's settings.");
		return false;
	}
	char map[PLATFORM_MAX_PATH];
	GetLowercaseMapName(map);
	BuildPath(Path_SM, path, size, "data/localsurf/wr/%s-%d.replay", map, 1.0 / GetTickInterval() > 80.0 ? 100 : 66);
	if (FileExists(path))
		return true;
	strcopy(reason, reasonSize, "The WR demo isn't here yet. Try again in a moment.");
	char why[PLATFORM_MAX_PATH];
	BuildPath(Path_SM, why, sizeof(why), "data/localsurf/wr/%s.txt", map);
	File f = OpenFile(why, "r");
	if (f != null)
	{
		f.ReadLine(reason, reasonSize);
		TrimString(reason);
		delete f;
	}
	return false;
}

public void OnClientSettingsChanged(int client)
{
	if (gB_Renaming || !IsOurs(client))
		return;
	char name[MAX_NAME_LENGTH];
	GetClientName(client, name, sizeof(name));
	if (!StrEqual(name, BOT_NAME))
		Name(client);
}

public void Shavit_OnReplayStart(int ent, int type, bool delay_elapsed)
{
	if (gB_Starting || IsOurs(ent))
		Name(ent);
}

bool IsOurs(int ent)
{
	if (ent < 1 || ent > MaxClients || !IsClientConnected(ent))
		return false;
	int serial = GetClientSerial(ent);
	for (int i = 1; i <= MaxClients; i++)
		if (gI_Bot[i] == serial)
			return true;
	return false;
}

void Name(int bot)
{
	if (bot < 1 || bot > MaxClients || !IsClientInGame(bot))
		return;
	Shavit_SetReplayCacheName(bot, BOT_NAME);
	gB_Renaming = true;
	SetClientName(bot, BOT_NAME);
	gB_Renaming = false;
}

Action Message_Say(UserMsg id, BfRead msg, const int[] players, int count, bool reliable, bool init)
{
	if (!gB_Renaming)
		return Plugin_Continue;
	char what[24];
	msg.ReadByte();
	msg.ReadByte();
	msg.ReadString(what, sizeof(what));
	return StrEqual(what, "#Cstrike_Name_Change") ? Plugin_Handled : Plugin_Continue;
}

public void OnClientDisconnect(int client)
{
	gI_Bot[client] = 0;
	gI_Line[client] = LINE_OFF;
	Forget(client);
}

public void OnClientCookiesCached(int client)
{
	char value[16], part[3][4];
	gH_Cookie.Get(client, value, sizeof(value));
	if (ExplodeString(value, " ", part, sizeof(part), sizeof(part[])) != sizeof(part))
		return;
	gI_Line[client] = Choice(part[0], 3);
	gI_Color[client] = Choice(part[1], sizeof(gI_Colors));
	gI_Far[client] = Choice(part[2], sizeof(gI_Ahead));
}

int Choice(const char[] text, int count)
{
	int i = StringToInt(text);
	return i >= 0 && i < count ? i : 0;
}

Action Command_Line(int client, int args)
{
	if (client == 0)
		return Plugin_Handled;
	Explain(client);
	ShowMenu(client);
	return Plugin_Handled;
}

void ShowMenu(int client)
{
	char text[48];
	Menu menu = new Menu(Menu_Line);
	menu.SetTitle("Line Options\n ");
	menu.AddItem("", gI_Line[client] == LINE_WR ? "Line: WR" : gI_Line[client] == LINE_BEST ? "Line: Personal Best" : "Line: off");
	Format(text, sizeof(text), "Color: %s", gS_Colors[gI_Color[client]]);
	menu.AddItem("", text);
	Format(text, sizeof(text), "Shows: %d second%s ahead", gI_Ahead[gI_Far[client]], gI_Ahead[gI_Far[client]] == 1 ? "" : "s");
	menu.AddItem("", text);
	menu.Display(client, MENU_TIME_FOREVER);
}

int Menu_Line(Menu menu, MenuAction action, int client, int item)
{
	if (action == MenuAction_Select)
	{
		if (item == 0)
		{
			gI_Line[client] = (gI_Line[client] + 1) % 3;
			Forget(client);
			Explain(client);
		}
		else if (item == 1)
			gI_Color[client] = (gI_Color[client] + 1) % sizeof(gI_Colors);
		else
			gI_Far[client] = (gI_Far[client] + 1) % sizeof(gI_Ahead);
		char value[16];
		Format(value, sizeof(value), "%d %d %d", gI_Line[client], gI_Color[client], gI_Far[client]);
		gH_Cookie.Set(client, value);
		ShowMenu(client);
	}
	else if (action == MenuAction_End)
		delete menu;
	return 0;
}

void Explain(int client)
{
	char path[PLATFORM_MAX_PATH], reason[192];
	if (gI_Line[client] != LINE_OFF && !LineFile(client, Shavit_GetClientTrack(client), path, reason, sizeof(reason)))
		Shavit_PrintToChat(client, "%s", reason);
}

bool LineFile(int client, int track, char path[PLATFORM_MAX_PATH], char[] reason, int size)
{
	if (gI_Line[client] == LINE_WR)
	{
		if (track == Track_Main)
			return FindRun(path, sizeof(path), reason, size);
		strcopy(reason, size, "There are no WR demos for bonuses.");
		return false;
	}
	char folder[PLATFORM_MAX_PATH], map[PLATFORM_MAX_PATH];
	GetLowercaseMapName(map);
	if (Shavit_GetReplayFolderPath_Stock(folder))
	{
		Shavit_GetReplayFilePath(0, track, 0, map, folder, path);
		if (FileExists(path))
			return true;
	}
	strcopy(reason, size, track == Track_Main ? "You have no personal best yet. Finish the map first." : "You have no personal best yet. Finish the bonus first.");
	return false;
}

void Forget(int client)
{
	delete gA_Path[client];
	gI_Track[client] = -1;
	gF_Retry[client] = 0.0;
	gI_Near[client] = 0;
	gF_Search[client] = 0.0;
}

public void Shavit_OnReplaySaved(int client, int style, float time, int jumps, int strafes, float sync, int track, int stage, float oldtime, float perfs, float avgvel, float maxvel, int timestamp, bool isbestreplay, bool istoolong, bool iscopy, const char[] replaypath, ArrayList frames, ArrayList offsets, int preframes, int postframes, const char[] name)
{
	for (int i = 1; i <= MaxClients; i++)
		if (gI_Line[i] == LINE_BEST && isbestreplay && stage == 0)
			Forget(i);
}

void Load(int client, int track)
{
	Forget(client);
	gI_Track[client] = track;
	gF_Retry[client] = GetGameTime() + 3.0;
	char path[PLATFORM_MAX_PATH], reason[192], map[PLATFORM_MAX_PATH];
	if (!LineFile(client, track, path, reason, sizeof(reason)))
		return;
	GetLowercaseMapName(map);
	frame_cache_t run;
	if (LoadReplayCache(run, 0, track, 0, path, map) && run.fTickrate > 1.0)
		gA_Path[client] = Thin(run);
	delete run.aFrames;
	delete run.aFrameOffsets;
}

ArrayList Thin(frame_cache_t run)
{
	ArrayList out = new ArrayList(sizeof(Point));
	float leap = 2.0 * FindConVar("sv_maxvelocity").FloatValue / run.fTickrate; // nobody moves this far in a tick
	frame_t f, last;
	Point p;
	for (int i = 0; i < run.aFrames.Length; i++)
	{
		run.aFrames.GetArray(i, f, sizeof(f));
		float at = i / run.fTickrate;
		bool cut = i > 0 && GetVectorDistance(f.pos, last.pos) > leap;
		bool jump = i > 0 && !cut && (last.flags & FL_ONGROUND) && !(f.flags & FL_ONGROUND) && f.pos[2] > last.pos[2];
		if (cut && p.at < (i - 1) / run.fTickrate)
			Push(out, p, last.pos, (i - 1) / run.fTickrate, false, false);
		if (i == 0 || cut || jump || at - p.at >= STEP || i == run.aFrames.Length - 1)
			Push(out, p, f.pos, at, cut, jump);
		last = f;
	}
	return out;
}

void Push(ArrayList out, Point p, const float pos[3], float at, bool cut, bool jump)
{
	p.pos = pos;
	p.at = at;
	p.cut = cut;
	p.jump = jump;
	p.until = 0.0;
	out.PushArray(p);
}

public void OnGameFrame()
{
	for (int i = 1; i <= MaxClients; i++)
		if (gI_Line[i] != LINE_OFF && IsClientInGame(i))
			Draw(i);
}

void Draw(int client)
{
	int who = client;
	if (!IsPlayerAlive(client))
	{
		who = GetEntPropEnt(client, Prop_Send, "m_hObserverTarget");
		if (who < 1 || who > MaxClients || !IsClientInGame(who))
			return;
	}
	int track = Shavit_IsReplayEntity(who) ? Shavit_GetReplayBotTrack(who) : Shavit_GetClientTrack(who);
	float now = GetGameTime();
	if (track < 0)
		return;
	if (track != gI_Track[client] || (gA_Path[client] == null && now > gF_Retry[client]))
		Load(client, track);
	ArrayList path = gA_Path[client];
	if (path == null)
		return;

	float pos[3];
	GetClientAbsOrigin(who, pos);
	Follow(client, path, pos);

	Point a, b;
	path.GetArray(gI_Near[client], a);
	float end = a.at + gI_Ahead[gI_Far[client]];
	int[] to = new int[1];
	to[0] = client;
	int drawn = 0;
	for (int i = gI_Near[client]; i + 1 < path.Length && a.at < end && drawn < BEAMS_A_TICK; i++, a = b)
	{
		path.GetArray(i + 1, b);
		if (a.until > now)
			continue;
		a.until = now + BEAM_LIFE - 0.05;
		path.SetArray(i, a);
		if (!b.cut)
		{
			TE_SetupBeamPoints(a.pos, b.pos, gI_Beam, 0, 0, 0, BEAM_LIFE, 2.0, 2.0, 0, 0.0, gI_Colors[gI_Color[client]], 0);
			TE_Send(to, 1);
			drawn++;
		}
		if (a.jump)
		{
			TE_SetupBeamRingPoint(a.pos, 31.0, 32.0, gI_Beam, 0, 0, 0, BEAM_LIFE, 2.0, 0.0, { 255, 255, 255, 255 }, 0, 0);
			TE_Send(to, 1);
			drawn++;
		}
	}
}

// Follow finds the point next to the player. It stays close to the last one, because a path can cross itself.
void Follow(int client, ArrayList path, const float pos[3])
{
	int from = gI_Near[client] - RoundToCeil(1.0 / STEP), to = gI_Near[client] + RoundToCeil(2.0 / STEP);
	float distance;
	int near = Nearest(path, pos, from < 0 ? 0 : from, to > path.Length ? path.Length : to, distance);
	if (distance > LOST && GetGameTime() > gF_Search[client])
	{
		gF_Search[client] = GetGameTime() + 0.25;
		near = Nearest(path, pos, 0, path.Length, distance);
	}
	gI_Near[client] = near;
}

int Nearest(ArrayList path, const float pos[3], int from, int to, float &distance)
{
	Point p;
	int near = from;
	distance = -1.0;
	for (int i = from; i < to; i++)
	{
		path.GetArray(i, p);
		float d = GetVectorDistance(pos, p.pos, true);
		if (distance < 0.0 || d < distance)
		{
			distance = d;
			near = i;
		}
	}
	distance = SquareRoot(distance);
	return near;
}
