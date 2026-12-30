// localsurf_runs: keeps every finished map, bonus and stage, so that the app can compare them. They go to
// data/localsurf/runs/<map>/<when>_<track>_<stage>_<milliseconds>.replay; stage 0 is the whole course. The app removes old ones.
// !analytics turns it off and on. The app has that setting too, so the plugin leaves a note for it in data/localsurf/runs.txt.
#include <sourcemod>
#include <shavit/core>
#include <shavit/replay-recorder>

#pragma semicolon 1
#pragma newdecls required

public Plugin myinfo = { name = "localsurf runs", author = "MySurf", description = "Keeps finished runs", version = "1.0" };

ConVar gCV_Enabled;

public void OnPluginStart()
{
	gCV_Enabled = CreateConVar("localsurf_runs", "1", "Keep finished runs and stages", _, true, 0.0, true, 1.0);
	RegConsoleCmd("sm_analytics", Command_Analytics, "Turn saving runs for analytics on or off");
}

Action Command_Analytics(int client, int args)
{
	bool on = !gCV_Enabled.BoolValue;
	char path[PLATFORM_MAX_PATH];
	if (!Folder(path, sizeof(path), ""))
	{
		ReplyToCommand(client, "Couldn't write to the server's folder.");
		return Plugin_Handled;
	}
	BuildPath(Path_SM, path, sizeof(path), "data/localsurf/runs.txt");
	File f = OpenFile(path, "w");
	if (f == null)
	{
		ReplyToCommand(client, "Couldn't write to the server's folder.");
		return Plugin_Handled;
	}
	f.WriteString(on ? "1" : "0", false);
	delete f;
	gCV_Enabled.BoolValue = on;
	if (client != 0)
		Shavit_PrintToChat(client, on ? "Finished runs and stages are saved for analytics." : "Runs are no longer saved for analytics. !analytics turns it on again.");
	return Plugin_Handled;
}

public Action Shavit_ShouldSaveReplayCopy(int client, int style, float time, int jumps, int strafes, float sync, int track, int stage, float oldtime, float perfs, float avgvel, float maxvel, int timestamp, bool isbestreplay, bool istoolong)
{
	return gCV_Enabled.BoolValue ? Plugin_Changed : Plugin_Continue;
}

// Moved at once: the timer names a copy after the second and the map, which is the same for a map and its last stage.
public void Shavit_OnReplaySaved(int client, int style, float time, int jumps, int strafes, float sync, int track, int stage, float oldtime, float perfs, float avgvel, float maxvel, int timestamp, bool isbestreplay, bool istoolong, bool iscopy, const char[] replaypath, ArrayList frames, ArrayList offsets, int preframes, int postframes, const char[] name)
{
	if (!iscopy || !gCV_Enabled.BoolValue)
		return;
	char path[PLATFORM_MAX_PATH], map[PLATFORM_MAX_PATH];
	GetLowercaseMapName(map);
	if (!Folder(path, sizeof(path), map))
	{
		LogError("Couldn't make the folder %s", path);
		return;
	}
	Format(path, sizeof(path), "%s/%d_%d_%d_%d.replay", path, timestamp, track, stage, RoundToNearest(time * 1000.0));
	if (!RenameFile(path, replaypath))
		LogError("Couldn't move %s to %s", replaypath, path);
}

bool Folder(char[] path, int size, const char[] map)
{
	char part[][] = { "data/localsurf", "data/localsurf/runs" };
	for (int i = 0; i < sizeof(part); i++)
	{
		BuildPath(Path_SM, path, size, part[i]);
		if (!DirExists(path))
			CreateDirectory(path, 511);
	}
	if (map[0] != '\0')
	{
		BuildPath(Path_SM, path, size, "data/localsurf/runs/%s", map);
		if (!DirExists(path))
			CreateDirectory(path, 511);
	}
	return DirExists(path);
}
