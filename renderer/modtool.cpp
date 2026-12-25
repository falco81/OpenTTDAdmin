/*
 * This file is part of OpenTTDAdmin and is compiled into OpenTTD.
 * It is free software; you can redistribute it and/or modify it under the terms of the
 * GNU General Public License as published by the Free Software Foundation, version 2.
 */

/** @file modtool.cpp Describes NewGRF files and tries, reads and changes the ones of a game for OpenTTDAdmin. */

#include "stdafx.h"
#include "company_func.h"
#include "core/backup_type.hpp"
#include "fileio_func.h"
#include "fios.h"
#include "gamelog.h"
#include "gfxinit.h"
#include "house.h"
#include "industry.h"
#include "industrytype.h"
#include "network/network.h"
#include "newgrf.h"
#include "newgrf_config.h"
#include "newgrf_object.h"
#include "newgrf_text.h"
#include "object_map.h"
#include "openttd.h"
#include "saveload/saveload.h"
#include "saveload/saveload_func.h"
#include "settings_func.h"
#include "settings_type.h"
#include "station_base.h"
#include "newgrf_station.h"
#include "string_func.h"
#include "strings_func.h"
#include "tar_type.h"
#include "town_map.h"
#include "vehicle_base.h"
#include "engine_base.h"
#include "genworld.h"
#include "3rdparty/nlohmann/json.hpp"
#include "table/strings.h"

#include <fstream>
#include <map>
#include <unistd.h>

#include "safeguards.h"

using nlohmann::json;

/** Text without the control codes of the game. */
static std::string Clean(std::string_view s) { return StrMakeValid(s, StringValidationSetting::AllowNewline); }

template <typename T>
static std::string TextOf(const T &list)
{
	auto s = GetGRFStringFromGRFText(list);
	return s.has_value() ? Clean(*s) : std::string{};
}

static std::string ErrorText(const GRFConfig &c, const GRFError &error)
{
	std::array<StringParameter, 3 + std::tuple_size_v<decltype(error.param_value)>> params{};
	auto it = params.begin();
	*it++ = error.custom_message;
	*it++ = c.filename;
	*it++ = error.data;
	for (const uint32_t &value : error.param_value) *it++ = value;
	return Clean(GetString(error.severity, GetStringWithArgs(error.message != STR_NULL ? error.message : STR_JUST_RAW_STRING, {params.begin(), it})));
}

/** Everything that identifies a NewGRF in a game, with what the game said about it. */
static json Brief(const GRFConfig &c)
{
	json j{{"id", FormatArrayAsHex(c.ident.grfid)}, {"md5", FormatArrayAsHex(c.ident.md5sum)}, {"file", c.filename}, {"name", Clean(c.GetName())}, {"version", c.version}, {"params", c.param}};
	auto &errors = j["errors"] = json::array();
	bool fatal = false;
	for (const GRFError &e : c.errors) {
		errors.push_back(ErrorText(c, e));
		fatal |= e.severity == STR_NEWGRF_ERROR_MSG_FATAL;
	}
	j["bad"] = fatal || c.status == GRFStatus::Disabled || c.status == GRFStatus::NotFound || c.flags.Test(GRFConfigFlag::Invalid);
	j["missing"] = c.status == GRFStatus::NotFound;
	return j;
}

/** Description of a file for the list of available mods. */
static json Describe(const GRFConfig &c)
{
	json j = Brief(c);
	j["text"] = TextOf(c.info);
	j["url"] = TextOf(c.url);
	j["minVersion"] = c.min_loadable_version;
	j["paramCount"] = c.num_valid_params;
	j["defaults"] = c.has_param_defaults || !c.param_info.empty();
	auto &infos = j["settings"] = json::array();
	for (const auto &p : c.param_info) {
		if (!p.has_value()) continue;
		json i{{"nr", p->param_nr}, {"bit", p->first_bit}, {"bits", p->num_bit}, {"min", p->min_value}, {"max", p->max_value}, {"def", p->def_value}, {"bool", p->type == GRFParameterType::Bool}, {"name", TextOf(p->name)}, {"text", TextOf(p->desc)}};
		auto &names = i["values"] = json::array();
		for (const auto &[value, name] : p->value_names) names.push_back({value, TextOf(name)});
		infos.push_back(std::move(i));
	}
	/* Where the bytes are, a whole file or a part of a tar. */
	const auto &tars = _tar_filelist[Subdirectory::NewGrf];
	std::string full = FioFindFullPath(Subdirectory::NewGrf, c.filename);
	if (full.empty()) {
		std::string key = c.filename;
		std::ranges::replace(key, '\\', '/');
		auto it = tars.find(key);
		if (it == tars.end()) {
			strtolower(key);
			it = tars.find(key);
		}
		if (it != tars.end()) {
			j["path"] = it->second.tar_filename;
			j["at"] = it->second.position;
			j["size"] = it->second.size;
		}
	} else {
		j["path"] = full;
	}
	return j;
}

static json List(const GRFConfigList &list)
{
	json j = json::array();
	for (const auto &c : list) if (!c->flags.Test(GRFConfigFlag::Static)) j.push_back(Brief(*c));
	return j;
}

[[noreturn]] static void Finish(const json &j)
{
	fmt::print("{}\n", j.dump(-1, ' ', false, json::error_handler_t::replace));
	fflush(stdout);
	_exit(0);
}

[[noreturn]] static void Fail(const char *code, const std::string &detail = {}) { Finish({{"error", code}, {"detail", detail}}); }

/** Read the wanted list. Files are found by ID and checksum, so names do not matter. */
static GRFConfigList ReadList(const char *path)
{
	GRFConfigList out;
	std::ifstream in(path);
	json j = json::parse(in, nullptr, false);
	if (!j.is_array()) Fail("list");
	for (const json &e : j) {
		GrfID id;
		MD5Hash md5;
		std::string ids = e.value("id", ""), sums = e.value("md5", "");
		if (!ConvertHexToBytes(ids, id) || !ConvertHexToBytes(sums, md5)) Fail("list", ids);
		const GRFConfig *have = FindGRFConfig(id, FindGRFConfigMode::Exact, &md5);
		if (have == nullptr) Fail("missing", e.value("name", ids));
		auto c = std::make_unique<GRFConfig>(*have);
		if (e.contains("params") && e["params"].is_array()) {
			std::vector<uint32_t> params;
			for (const json &p : e["params"]) if (params.size() < GRFConfig::MAX_NUM_PARAMS) params.push_back(p.get<uint32_t>());
			c->SetParams(params);
		}
		out.push_back(std::move(c));
	}
	return out;
}

/** Load a saved game the way a dedicated server does, so that nothing is added to it. */
static void LoadGame(const char *path)
{
	_networking = _network_server = _network_dedicated = true;
	_game_mode = GameMode::Normal;
	SaveLoadResult r = SaveOrLoad(path, SaveLoadOperation::Load, DetailedFileType::GameFile, Subdirectory::None, false);
	_networking = _network_server = _network_dedicated = false;
	if (r != SaveLoadResult::Ok) {
		/* The list is known even if a file of it is missing. */
		auto e = GetSaveLoadErrorMessage();
		Finish({{"error", "load"}, {"detail", Clean(e.GetDecodedString())}, {"mods", List(_grfconfig)}});
	}
	_local_company = _current_company = COMPANY_SPECTATOR;
}

/** Let the game run for a while. A mod that breaks it ends this process instead of the server. */
static void RunTicks(int ticks)
{
	_pause_mode = {};
	for (int i = 0; i < ticks; i++) StateGameLoop();
}

/** How many things in the game come from each NewGRF. */
static json Uses()
{
	std::map<std::string, std::map<std::string, uint>> uses;
	auto add = [&](GrfID id, const char *what) { if (!id.Empty() && id != INVALID_GRFID) uses[FormatArrayAsHex(id)][what]++; };
	for (const Vehicle *v : Vehicle::Iterate()) if (v->IsPrimaryVehicle()) {
		std::set<GrfID> parts;
		for (const Vehicle *u = v; u != nullptr; u = u->Next()) if (const Engine *e = Engine::GetIfValid(u->engine_type); e != nullptr) parts.insert(e->GetGRFID());
		for (GrfID id : parts) add(id, "vehicles");
	}
	for (const Industry *i : Industry::Iterate()) add(GetIndustrySpec(i->type)->grf_prop.grfid, "industries");
	for (const BaseStation *s : BaseStation::Iterate()) {
		std::set<GrfID> parts;
		for (const auto &l : s->speclist) if (l.spec != nullptr) parts.insert(l.grfid);
		for (const auto &l : s->roadstop_speclist) if (l.spec != nullptr) parts.insert(l.grfid);
		for (GrfID id : parts) add(id, "stations");
	}
	for (TileIndex t : Map::Iterate()) {
		if (IsTileType(t, TileType::House)) {
			HouseID house = GetHouseType(t);
			GrfID from = HouseSpec::Get(house)->grf_prop.grfid;
			if (GetHouseNorthPart(house) == TileIndexDiff{}) add(from, "houses");
		} else if (IsTileType(t, TileType::Object)) {
			add(ObjectSpec::GetByTile(t)->grf_prop.grfid, "objects");
		}
	}
	json j = json::object();
	for (const auto &[id, what] : uses) j[id] = what;
	return j;
}

/**
 * Do one job and end the process. The result is one line of JSON.
 * scan: describe all files. read SAVE: list of a game. new LIST CLIMATE: try the list on a small new map.
 * change SAVE LIST OUT: write the game with another list. test SAVE: load and run a game.
 */
void RunModTool(const std::string &job)
{
	auto arg = [](const char *name) { const char *v = getenv(name); return v == nullptr ? "" : v; };
	if (_all_grfs.empty()) ScanNewGRFFiles(nullptr);
	if (job == "scan") {
		json j = json::array();
		for (const auto &c : _all_grfs) j.push_back(Describe(*c));
		Finish({{"files", j}});
	}
	LoadFromConfig(); // the game does it only after the video driver has started
	const char *save = arg("OPENTTD_MOD_SAVE");
	if (job == "read") {
		LoadGame(save);
		Finish({{"mods", List(_grfconfig)}, {"uses", Uses()}});
	}
	if (job == "new") {
		_grfconfig_newgame = ReadList(arg("OPENTTD_MOD_LIST"));
		_settings_newgame.game_creation.landscape = static_cast<LandscapeType>(std::clamp(arg("OPENTTD_MOD_CLIMATE")[0] - '0', 0, 3));
		_settings_newgame.game_creation.map_x = _settings_newgame.game_creation.map_y = 7;
		_settings_newgame.game_creation.generation_seed = 1;
		_settings_game = _settings_newgame;
		ResetGRFConfig(true);
		_game_mode = GameMode::Normal;
		GenerateWorldSetCallback(nullptr);
		GenerateWorld(GWM_NEWGAME, 1 << 7, 1 << 7, false);
		if (_grfconfig.size() != _grfconfig_newgame.size()) Fail("list");
		_local_company = _current_company = COMPANY_SPECTATOR;
		json list = List(_grfconfig);
		RunTicks(300);
		Finish({{"mods", list}});
	}
	if (job == "change") {
		LoadGame(save);
		GRFConfigList want = ReadList(arg("OPENTTD_MOD_LIST"));
		_gamelog.StartAction(GamelogActionType::GRF);
		_gamelog.GRFUpdate(_grfconfig, want);
		_gamelog.StopAction();
		_grfconfig = std::move(want);
		_networking = _network_server = _network_dedicated = true;
		ReloadNewGRFData();
		json list = List(_grfconfig);
		SaveLoadResult r = SaveOrLoad(arg("OPENTTD_MOD_OUT"), SaveLoadOperation::Save, DetailedFileType::GameFile, Subdirectory::None, false);
		if (r != SaveLoadResult::Ok) Fail("save");
		Finish({{"mods", list}});
	}
	if (job == "test") {
		LoadGame(save);
		json list = List(_grfconfig);
		RunTicks(600);
		Finish({{"mods", list}});
	}
	Fail("job");
}
