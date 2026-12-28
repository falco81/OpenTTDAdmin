/*
 * This file is part of OpenTTDAdmin and is compiled into OpenTTD.
 * It is free software; you can redistribute it and/or modify it under the terms of the
 * GNU General Public License as published by the Free Software Foundation, version 2.
 */

/** @file modtool.cpp Describes NewGRF files, reads scripts and scenarios, and tries and changes mods of a game for OpenTTDAdmin. */

#include "stdafx.h"
#include "ai/ai.hpp"
#include "ai/ai_config.hpp"
#include "ai/ai_info.hpp"
#include "game/game.hpp"
#include "game/game_config.hpp"
#include "game/game_info.hpp"
#include "company_base.h"
#include "clear_map.h"
#include "industry_map.h"
#include "tile_map.h"
#include "tree_map.h"
#include "water_map.h"
#include "timer/timer_game_calendar.h"
#include "company_func.h"
#include "core/backup_type.hpp"
#include "fileio_func.h"
#include "fios.h"
#include "gamelog.h"
#include "gfx_func.h"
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
#include "engine_gui.h"
#include "vehicle_func.h"
#include "spritecache.h"
#include "blitter/factory.hpp"
#include "zoom_func.h"
#include "genworld.h"
#include "3rdparty/nlohmann/json.hpp"
#include "table/strings.h"

#include <png.h>

#include <algorithm>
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
	/* The game itself never fills in the defaults of a mod from the configuration file, missing values are zero. */
	GRFConfig fresh(c);
	fresh.SetParameterDefaults();
	j["params"] = fresh.param;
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
/* ---- pictures of what is in a mod ---- */

/** Something to draw: a vehicle as in the list for buying, or a sprite. */
struct Drawable {
	EngineID engine = EngineID::Invalid();
	SpriteID sprite = 0;
	Rect box{}; ///< Used part of the canvas after the first try, relative to the origin.
	int Width() const { return this->box.right - this->box.left + 1; }
	int Height() const { return this->box.bottom - this->box.top + 1; }
};

static constexpr int SCRATCH = 1024; ///< Size of the canvas for measuring.

template <typename F>
static void DrawOn(std::vector<uint32_t> &buf, int width, int height, F draw)
{
	DrawPixelInfo dpi{.dst_ptr = buf.data(), .left = 0, .top = 0, .width = width, .height = height, .pitch = width, .zoom = ZoomLevel::Min};
	AutoRestoreBackup screen_backup(_screen, dpi);
	AutoRestoreBackup anim_backup(_screen_disable_anim, true);
	AutoRestoreBackup dpi_backup(_cur_dpi, &dpi);
	draw();
}

static void DrawIt(const Drawable &d, int x, int y)
{
	if (d.engine != EngineID::Invalid()) {
		DrawVehicleEngine(x - SCRATCH / 2, x + SCRATCH / 2, x, y, d.engine, GetEnginePalette(d.engine, CompanyID::Begin()), EngineImageType::Purchase);
	} else {
		DrawSprite(d.sprite, PAL_NONE, x, y);
	}
}

/** Find out which pixels a thing covers. Returns false if there is nothing to see. */
static bool Measure(Drawable &d)
{
	static std::vector<uint32_t> buf;
	buf.assign(static_cast<size_t>(SCRATCH) * SCRATCH, 0);
	DrawOn(buf, SCRATCH, SCRATCH, [&]() { DrawIt(d, SCRATCH / 2, SCRATCH / 2); });
	int l = SCRATCH, t = SCRATCH, r = -1, b = -1;
	for (int y = 0; y < SCRATCH; y++) {
		for (int x = 0; x < SCRATCH; x++) {
			if (buf[static_cast<size_t>(y) * SCRATCH + x] >> 24 == 0) continue;
			l = std::min(l, x); r = std::max(r, x); t = std::min(t, y); b = std::max(b, y);
		}
	}
	if (r < 0) return false;
	d.box = {l - SCRATCH / 2, t - SCRATCH / 2, r - SCRATCH / 2, b - SCRATCH / 2};
	return d.Width() >= 8 && d.Height() >= 8;
}

static bool WritePng(const std::string &path, const std::vector<uint32_t> &buf, int width, int height)
{
	FILE *f = fopen(path.c_str(), "wb");
	if (f == nullptr) return false;
	png_structp png = png_create_write_struct(PNG_LIBPNG_VER_STRING, nullptr, nullptr, nullptr);
	png_infop info = png_create_info_struct(png);
	if (setjmp(png_jmpbuf(png))) {
		png_destroy_write_struct(&png, &info);
		fclose(f);
		return false;
	}
	png_init_io(png, f);
	png_set_IHDR(png, info, width, height, 8, PNG_COLOR_TYPE_RGB_ALPHA, PNG_INTERLACE_NONE, PNG_COMPRESSION_TYPE_DEFAULT, PNG_FILTER_TYPE_DEFAULT);
	png_write_info(png, info);
	png_set_bgr(png);
	for (int y = 0; y < height; y++) png_write_row(png, reinterpret_cast<png_const_bytep>(buf.data() + static_cast<size_t>(y) * width));
	png_write_end(png, info);
	png_destroy_write_struct(&png, &info);
	return fclose(f) == 0;
}

/** Take some of the things, spread over the whole mod. */
static std::vector<Drawable> Spread(const std::vector<Drawable> &all, size_t count)
{
	if (all.size() <= count) return all;
	std::vector<Drawable> out;
	for (size_t i = 0; i < count; i++) {
		size_t from = i * all.size() / count, to = (i + 1) * all.size() / count;
		out.push_back(*std::max_element(all.begin() + from, all.begin() + to, [](const Drawable &a, const Drawable &b) { return a.Width() * a.Height() < b.Width() * b.Height(); }));
	}
	return out;
}

/** Put things into centred rows. Leaves out what does not fit and returns how many are there. */
static size_t Collage(const std::vector<Drawable> &list, int width, int height, const std::string &path)
{
	constexpr int GAP = 14;
	struct Row { std::vector<const Drawable *> items; int width = 0; int height = 0; };
	std::vector<Row> rows;
	int used = 0;
	size_t count = 0;
	for (const Drawable &d : list) {
		if (d.Width() > width - 2 * GAP || d.Height() > height - 2 * GAP) continue;
		bool fits = !rows.empty() && rows.back().width + GAP + d.Width() <= width - 2 * GAP;
		int grow = fits ? std::max(0, d.Height() - rows.back().height) : d.Height() + GAP;
		if (used + grow > height - GAP) continue;
		if (!fits) rows.emplace_back();
		Row &row = rows.back();
		row.width += d.Width() + (row.items.empty() ? 0 : GAP);
		row.height = std::max(row.height, d.Height());
		row.items.push_back(&d);
		used += grow;
		count++;
	}
	if (count == 0) return 0;
	std::vector<uint32_t> buf(static_cast<size_t>(width) * height, 0);
	DrawOn(buf, width, height, [&]() {
		int space = (height - used + GAP) / static_cast<int>(rows.size() + 1), y = space;
		for (const Row &row : rows) {
			int x = (width - row.width) / 2;
			for (const Drawable *d : row.items) {
				DrawIt(*d, x - d->box.left, y + row.height - d->Height() - d->box.top);
				x += d->Width() + GAP;
			}
			y += row.height + space + (rows.size() > 1 ? 0 : GAP);
		}
	});
	/* Only the used part, so that the web page can make a few small things larger. */
	int l = width, t = height, right = -1, b = -1;
	for (int y = 0; y < height; y++) {
		for (int x = 0; x < width; x++) {
			if (buf[static_cast<size_t>(y) * width + x] >> 24 == 0) continue;
			l = std::min(l, x); right = std::max(right, x); t = std::min(t, y); b = std::max(b, y);
		}
	}
	if (right < 0) return 0;
	int w = right - l + 1, h = b - t + 1;
	std::vector<uint32_t> cut(static_cast<size_t>(w) * h);
	for (int y = 0; y < h; y++) std::copy_n(buf.begin() + static_cast<size_t>(y + t) * width + l, w, cut.begin() + static_cast<size_t>(y) * w);
	return WritePng(path, cut, w, h) ? count : 0;
}

/** Things from a list of sprites that are large enough to show something. */
static std::vector<Drawable> Pick(const std::vector<SpriteID> &sprites)
{
	std::vector<Drawable> out;
	/* Decoding all of a large mod would take long. */
	size_t step = std::max<size_t>(1, sprites.size() / 600);
	for (size_t i = 0; i < sprites.size(); i += step) {
		Drawable d{.sprite = sprites[i]};
		if (Measure(d) && d.Width() >= 40 && d.Height() >= 24) out.push_back(d);
	}
	return out;
}

/** Sprites straight from the file, for mods that do nothing alone, for example because they extend another mod. */
static std::vector<Drawable> FindInFile(const GRFConfig &c)
{
	SpriteFile &file = OpenCachedSpriteFile(c.filename, Subdirectory::NewGrf, c.palette & GRFP_USE_MASK);
	const bool v2 = file.GetContainerVersion() >= 2;
	if (file.GetContainerVersion() == 0) return {};
	ReadGRFSpriteOffsets(file);
	if (v2 && file.ReadByte() != 0) return {};
	std::vector<SpriteID> sprites;
	SpriteID next = GetMaxSpriteID();
	for (uint n = 0; sprites.size() < 200000; n++) {
		size_t pos = file.GetPos();
		uint32_t num = v2 ? file.ReadDword() : file.ReadWord();
		if (num == 0) break;
		if (file.ReadByte() == 0xFF) {
			file.SkipBytes(num);
			continue;
		}
		file.SeekTo(pos, SEEK_SET);
		if (LoadNextSprite(next, file, n)) sprites.push_back(next++);
	}
	return Pick(sprites);
}

/** Everything in a mod that can be drawn in the current landscape. */
static std::vector<Drawable> FindDrawables(const GRFConfig &c)
{
	std::vector<Drawable> out;
	for (const Engine *e : Engine::Iterate()) {
		if (e->GetGRFID() != c.ident.grfid || !e->IsEnabled()) continue;
		Drawable d{.engine = e->index};
		if (Measure(d)) out.push_back(d);
		if (out.size() >= 400) break;
	}
	if (out.size() >= 2) return out;
	out.clear();
	std::vector<SpriteID> sprites;
	for (SpriteID i = 0; i < GetMaxSpriteID(); i++) {
		if (!SpriteExists(i) || GetSpriteType(i) != SpriteType::Normal) continue;
		const SpriteFile *f = GetOriginFile(i);
		if (f == nullptr || !f->GetFilename().ends_with(c.filename)) continue;
		sprites.push_back(i);
	}
	return Pick(sprites);
}

/** Draw a small and a large picture of a mod in the landscape where most of it can be seen. */
[[noreturn]] static void Preview(const std::string &path, const char *list, bool only_file)
{
	_networking = _network_server = _network_dedicated = false;
	for (int climate = 0; climate < 5; climate++) {
		_grfconfig_newgame = ReadList(list);
		if (_grfconfig_newgame.size() != 1) Fail("list");
		if (only_file) climate = 4;
		const bool from_file = climate == 4; // nothing was found with the mod switched on
		std::unique_ptr<GRFConfig> mod = std::make_unique<GRFConfig>(*_grfconfig_newgame.front());
		if (from_file) {
			_grfconfig_newgame.clear();
		} else {
			_grfconfig_newgame.front()->SetParameterDefaults();
		}
		_settings_newgame.game_creation.landscape = static_cast<LandscapeType>(climate % 4);
		_settings_newgame.game_creation.map_x = _settings_newgame.game_creation.map_y = 6;
		_settings_newgame.game_creation.generation_seed = 1;
		_settings_game = _settings_newgame;
		ResetGRFConfig(true);
		_game_mode = GameMode::Normal;
		GenerateWorldSetCallback(nullptr);
		GenerateWorld(GWM_EMPTY, 1 << 6, 1 << 6, false);
		if (!from_file && (_grfconfig.empty() || _grfconfig.front()->status == GRFStatus::Disabled)) continue;
		_gui_scale = 200;
		_gui_zoom = ZoomLevel::In2x;
		std::vector<Drawable> all = from_file ? FindInFile(*mod) : FindDrawables(*_grfconfig.front());
		if (all.empty()) continue;
		size_t small = Collage(Spread(all, all.front().sprite == 0 ? 12 : 7), all.front().sprite == 0 ? 480 : 640, all.front().sprite == 0 ? 270 : 360, path + "-s.png");
		size_t large = Collage(Spread(all, 40), 1280, 800, path + "-l.png");
		if (small == 0 || large == 0) continue;
		Finish({{"pictures", large}});
	}
	Finish({{"pictures", 0}});
}

/* ---- scripts ---- */

/** Everything the page needs to offer a script and its settings. */
static json DescribeScripts(const ScriptInfoList &list)
{
	json out = json::array();
	for (const auto &[_, info] : list) {
		json settings = json::array();
		for (const ScriptConfigItem &i : *info->GetConfigList()) {
			json labels = json::array();
			for (const auto &[v, text] : i.labels) labels.push_back({v, Clean(text)});
			settings.push_back({{"name", Clean(i.name)}, {"text", Clean(i.description)}, {"min", i.min_value}, {"max", i.max_value}, {"def", i.default_value}, {"step", std::max(1, i.step_size)},
				{"bool", i.flags.Test(ScriptConfigFlag::Boolean)}, {"dev", i.flags.Test(ScriptConfigFlag::Developer)}, {"values", labels}});
		}
		out.push_back({{"name", Clean(info->GetName())}, {"short", Clean(info->GetShortName())}, {"number", info->GetVersion()}, {"author", Clean(info->GetAuthor())}, {"text", Clean(info->GetDescription())},
			{"date", Clean(info->GetDate())}, {"url", Clean(info->GetURL())}, {"path", info->GetTarFile().empty() ? info->GetMainScript() : info->GetTarFile()}, {"settings", settings}});
	}
	return out;
}

static json OneScript(const ScriptConfig &c)
{
	if (!c.HasScript()) return nullptr;
	return {{"name", Clean(c.GetName())}, {"number", c.GetVersion()}, {"settings", Clean(c.SettingsToString())}};
}

/** Scripts of the loaded game. */
static json RunningScripts()
{
	json ais = json::object();
	for (const Company *c : Company::Iterate()) {
		if (c->is_ai) ais[fmt::format("{}", c->index.base() + 1)] = OneScript(*AIConfig::GetConfig(c->index, AIConfig::ScriptSettingSource::ForceCurrentGame));
	}
	return {{"ai", ais}, {"gs", OneScript(*GameConfig::GetConfig(GameConfig::ScriptSettingSource::ForceCurrentGame))}};
}

/* ---- maps of scenarios ---- */

static uint32_t TileColour(TileIndex t)
{
	int light = 0; // the sun shines from the top left corner of the picture
	const uint x = TileX(t), y = TileY(t);
	if (x + 1 < Map::SizeX() && y > 0) light = static_cast<int>(TileHeight(t)) - static_cast<int>(TileHeight(TileXY(x + 1, y - 1)));
	int r = 0, g = 0, b = 0;
	auto set = [&](int cr, int cg, int cb) { r = cr; g = cg; b = cb; };
	const int h = TileHeight(t);
	auto land = [&]() {
		if (_settings_game.game_creation.landscape == LandscapeType::Tropic && GetTropicZone(t) == TropicZone::Desert) { set(206, 178, 112); return; }
		if (_settings_game.game_creation.landscape == LandscapeType::Arctic && h > _settings_game.game_creation.snow_line_height) { set(232, 238, 242); return; }
		set(std::min(98 + h * 5, 176), std::min(142 + h * 2, 168), std::min(70 + h * 3, 128));
	};
	switch (GetTileType(t)) {
		case TileType::Void: set(20, 30, 40); light = 0; break;
		case TileType::Water: if (IsWater(t)) { set(52, 98, 158); light = 0; } else { set(120, 140, 150); } break;
		case TileType::Trees: land(); r = r * 11 / 20; g = g * 15 / 20; b = b * 11 / 20; break;
		case TileType::House: set(196, 72, 56); break;
		case TileType::Industry: set(222, 172, 40); break;
		case TileType::Railway: set(70, 70, 74); break;
		case TileType::Road: set(116, 112, 108); break;
		case TileType::Station: set(170, 90, 190); break;
		default: land(); break;
	}
	light = std::clamp(light, -2, 2) * 16;
	auto one = [&](int v) { return static_cast<uint32_t>(std::clamp(v + light, 0, 255)); };
	return 0xFF000000U | one(r) << 16 | one(g) << 8 | one(b);
}

/** Draw a loaded map from above and describe it. */
[[noreturn]] static void Overview(const std::string &path)
{
	const uint step = std::max(1U, std::max(Map::SizeX(), Map::SizeY()) / 1024);
	const uint w = Map::SizeX() / step, h = Map::SizeY() / step;
	std::vector<uint32_t> buf(static_cast<size_t>(w) * h);
	for (uint y = 0; y < h; y++) {
		for (uint x = 0; x < w; x++) buf[static_cast<size_t>(y) * w + (w - 1 - x)] = TileColour(TileXY(x * step, y * step));
	}
	if (!WritePng(path, buf, w, h)) Fail("save");
	Finish({{"pictures", 1}, {"mods", List(_grfconfig)}, {"map", {{"x", Map::SizeX()}, {"y", Map::SizeY()}, {"year", TimerGameCalendar::year.base()}, {"climate", to_underlying(_settings_game.game_creation.landscape)},
		{"towns", Town::GetNumItems()}, {"industries", Industry::GetNumItems()}, {"companies", Company::GetNumItems()}}}});
}

void RunModTool(const std::string &job)
{
	auto arg = [](const char *name) { const char *v = getenv(name); return v == nullptr ? "" : v; };
	if (_all_grfs.empty()) ScanNewGRFFiles(nullptr);
	if (job == "scan") {
		json j = json::array();
		for (const auto &c : _all_grfs) j.push_back(Describe(*c));
		Finish({{"files", j}});
	}
	if (job == "scripts") Finish({{"ai", DescribeScripts(*AI::GetUniqueInfoList())}, {"gs", DescribeScripts(*Game::GetUniqueInfoList())}});
	LoadFromConfig(); // the game does it only after the video driver has started
	const char *save = arg("OPENTTD_MOD_SAVE");
	if (job == "read") {
		LoadGame(save);
		Finish({{"mods", List(_grfconfig)}, {"uses", Uses()}, {"scripts", RunningScripts()}});
	}
	if (job == "overview") { // a scenario is drawn even if some of its mods are missing
		_game_mode = GameMode::Normal;
		if (SaveOrLoad(save, SaveLoadOperation::Load, DetailedFileType::GameFile, Subdirectory::None, false) != SaveLoadResult::Ok) Fail("load");
		Overview(arg("OPENTTD_MOD_OUT"));
	}
	if (job == "preview") Preview(arg("OPENTTD_MOD_OUT"), arg("OPENTTD_MOD_LIST"), arg("OPENTTD_MOD_RAW")[0] != 0);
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
