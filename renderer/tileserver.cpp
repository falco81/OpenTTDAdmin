/*
 * This file is part of OpenTTDAdmin and is compiled into OpenTTD.
 * It is free software; you can redistribute it and/or modify it under the terms of the
 * GNU General Public License as published by the Free Software Foundation, version 2.
 */

/** @file tileserver.cpp Draws parts of a loaded saved game for the web map of OpenTTDAdmin. */

#include "stdafx.h"
#include "blitter/factory.hpp"
#include "company_base.h"
#include "company_func.h"
#include "core/backup_type.hpp"
#include "gfx_func.h"
#include "landscape.h"
#include "map_func.h"
#include "openttd.h"
#include "palette_func.h"
#include "settings_type.h"
#include "station_base.h"
#include "strings_func.h"
#include "tile_cmd.h"
#include "town.h"
#include "town_map.h"
#include "transparency.h"
#include "station_map.h"
#include "viewport_func.h"
#include "zoom_func.h"
#include "3rdparty/nlohmann/json.hpp"
#include "table/strings.h"

#include <png.h>
#include <csignal>
#include <dirent.h>
#include <fcntl.h>
#include <poll.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <sys/wait.h>
#include <unistd.h>

#include "safeguards.h"

#undef sscanf // the input comes from OpenTTDAdmin only
#undef atoi



static constexpr int EDGE = 512; ///< Width and height of one picture.
static constexpr int TOP_MARGIN = 256; ///< Room above the map for mountains, in pixels at normal zoom.

/** Horizontal distance between the left end of the map and the world origin, at normal zoom. */
static int OriginX() { return static_cast<int>(Map::SizeX() * TILE_PIXELS); }

/** Draw a rectangle of the map. The position is given in pixels of the chosen zoom level. */
static void Draw(uint8_t *buf, int width, int height, ZoomLevel zoom, int x, int y)
{
	std::fill_n(buf, static_cast<size_t>(width) * height, 0);
	Viewport vp{};
	vp.zoom = zoom;
	vp.width = width;
	vp.height = height;
	vp.virtual_left = ScaleByZoom(x, zoom) - OriginX() * static_cast<int>(ZOOM_BASE);
	vp.virtual_top = ScaleByZoom(y, zoom) - TOP_MARGIN * static_cast<int>(ZOOM_BASE);
	vp.virtual_width = ScaleByZoom(width, zoom);
	vp.virtual_height = ScaleByZoom(height, zoom);
	vp.overlay = nullptr;

	DrawPixelInfo dpi{.dst_ptr = buf, .left = 0, .top = 0, .width = width, .height = height, .pitch = width, .zoom = ZoomLevel::Min};
	AutoRestoreBackup screen_backup(_screen, dpi);
	AutoRestoreBackup anim_backup(_screen_disable_anim, true);
	AutoRestoreBackup dpi_backup(_cur_dpi, &dpi);
	ViewportDoDraw(vp, vp.virtual_left, vp.virtual_top, vp.virtual_left + vp.virtual_width, vp.virtual_top + vp.virtual_height);
}

static std::string EncodePng(const uint8_t *buf, int width, int height)
{
	std::string out;
	png_structp png = png_create_write_struct(PNG_LIBPNG_VER_STRING, nullptr, nullptr, nullptr);
	png_infop info = png_create_info_struct(png);
	if (setjmp(png_jmpbuf(png))) {
		png_destroy_write_struct(&png, &info);
		return {};
	}
	png_set_write_fn(png, &out, [](png_structp p, png_bytep data, size_t len) {
		static_cast<std::string *>(png_get_io_ptr(p))->append(reinterpret_cast<char *>(data), len);
	}, nullptr);
	png_set_compression_level(png, 4);
	png_set_filter(png, 0, PNG_FILTER_NONE);
	png_set_IHDR(png, info, width, height, 8, PNG_COLOR_TYPE_PALETTE, PNG_INTERLACE_NONE, PNG_COMPRESSION_TYPE_DEFAULT, PNG_FILTER_TYPE_DEFAULT);
	png_color palette[256];
	for (uint i = 0; i < 256; i++) palette[i] = {_cur_palette.palette[i].r, _cur_palette.palette[i].g, _cur_palette.palette[i].b};
	palette[0] = {0, 0, 0};
	png_set_PLTE(png, info, palette, 256);
	png_write_info(png, info);
	for (int y = 0; y < height; y++) png_write_row(png, const_cast<png_bytep>(buf + static_cast<size_t>(y) * width));
	png_write_end(png, info);
	png_destroy_write_struct(&png, &info);
	return out;
}

/** Draw at the smallest zoom of the game and halve that, as plain RGB. */
static std::string DrawHalved(int x, int y)
{
	static std::vector<uint8_t> buf(static_cast<size_t>(EDGE) * 2 * EDGE * 2);
	Draw(buf.data(), EDGE * 2, EDGE * 2, ZoomLevel::Out8x, x * 2, y * 2);
	std::string out(static_cast<size_t>(EDGE) * EDGE * 3, '\0');
	auto *o = reinterpret_cast<uint8_t *>(out.data());
	for (int row = 0; row < EDGE; row++) {
		const uint8_t *a = &buf[static_cast<size_t>(row) * 2 * EDGE * 2], *b = a + EDGE * 2;
		for (int col = 0; col < EDGE; col++, a += 2, b += 2) {
			uint r = 0, g = 0, l = 0;
			for (uint8_t i : {a[0], a[1], b[0], b[1]}) {
				if (i == 0) continue;
				const Colour &c = _cur_palette.palette[i];
				r += c.r; g += c.g; l += c.b;
			}
			*o++ = r / 4; *o++ = g / 4; *o++ = l / 4;
		}
	}
	return out;
}

/** Position of a point on the map in pixels at normal zoom. */
static nlohmann::json PixelOf(TileIndex tile)
{
	Point pt = RemapCoords(TileX(tile) * TILE_SIZE + TILE_SIZE / 2, TileY(tile) * TILE_SIZE + TILE_SIZE / 2, GetTilePixelZ(tile));
	return nlohmann::json::array({pt.x / static_cast<int>(ZOOM_BASE) + OriginX(), pt.y / static_cast<int>(ZOOM_BASE) + TOP_MARGIN});
}

/** Text without the control codes of the game. */
static std::string Plain(const std::string &s) { return StrMakeValid(s, {}); }

static std::string Info()
{
	nlohmann::json j;
	j["width"] = (Map::SizeX() + Map::SizeY()) * TILE_PIXELS;
	j["height"] = (Map::SizeX() + Map::SizeY()) * TILE_PIXELS / 2 + TOP_MARGIN * 2;
	j["originX"] = OriginX();
	j["originY"] = TOP_MARGIN;
	auto &towns = j["towns"] = nlohmann::json::array();
	for (const Town *t : Town::Iterate()) {
		towns.push_back({{"n", Plain(GetString(STR_TOWN_NAME, t->index))}, {"p", t->cache.population}, {"c", t->larger_town}, {"at", PixelOf(t->xy)}});
	}
	auto &stations = j["stations"] = nlohmann::json::array();
	for (const Station *s : Station::Iterate()) {
		uint f = 0;
		if (s->facilities.Test(StationFacility::Train)) f |= 1;
		if (s->facilities.Test(StationFacility::TruckStop)) f |= 2;
		if (s->facilities.Test(StationFacility::BusStop)) f |= 4;
		if (s->facilities.Test(StationFacility::Airport)) f |= 8;
		if (s->facilities.Test(StationFacility::Dock)) f |= 16;
		stations.push_back({{"n", Plain(GetString(STR_STATION_NAME, s->index, StationFacilities{}))}, {"o", s->owner < MAX_COMPANIES ? s->owner.base() + 1 : 0}, {"f", f}, {"at", PixelOf(s->xy)}});
	}
	return j.dump(-1, ' ', false, nlohmann::json::error_handler_t::replace);
}

/** Describe the tile that is drawn at the given pixel (normal zoom). */
static std::string Query(int x, int y)
{
	nlohmann::json j;
	Point pt = InverseRemapCoords2((x - OriginX()) * static_cast<int>(ZOOM_BASE), (y - TOP_MARGIN) * static_cast<int>(ZOOM_BASE));
	if (pt.x < 0 || pt.y < 0) return "{}";
	TileIndex tile = TileVirtXY(pt.x, pt.y);
	if (!IsValidTile(tile)) return "{}";
	TileDesc td{};
	td.owner_type[0] = STR_LAND_AREA_INFORMATION_OWNER;
	td.owner.fill(INVALID_OWNER);
	GetTileDesc(tile, td);
	j["x"] = TileX(tile);
	j["y"] = TileY(tile);
	j["height"] = TileHeight(tile);
	j["what"] = Plain(GetString(td.str, td.dparam));
	auto &owners = j["owners"] = nlohmann::json::array();
	for (Owner o : td.owner) {
		if (o >= MAX_COMPANIES) continue;
		int id = o.base() + 1;
		if (std::ranges::find(owners, nlohmann::json(id)) == owners.end()) owners.push_back(id);
	}
	if (IsTileType(tile, TileType::Station) && Station::IsExpected(BaseStation::GetByTile(tile))) {
		j["station"] = Plain(GetString(STR_STATION_NAME, GetStationIndex(tile), StationFacilities{}));
	}
	if (const Town *t = ClosestTownFromTile(tile, UINT_MAX); t != nullptr) j["town"] = Plain(GetString(STR_TOWN_NAME, t->index));
	return j.dump(-1, ' ', false, nlohmann::json::error_handler_t::replace);
}

static bool SendAll(int fd, const std::string &body)
{
	uint32_t len = static_cast<uint32_t>(body.size());
	std::string out(reinterpret_cast<const char *>(&len), 4);
	out += body;
	for (size_t done = 0; done < out.size();) {
		ssize_t n = send(fd, out.data() + done, out.size() - done, MSG_NOSIGNAL);
		if (n <= 0) return false;
		done += n;
	}
	return true;
}

static void Serve(int fd)
{
	static std::vector<uint8_t> buf(static_cast<size_t>(EDGE) * EDGE);
	FILE *in = fdopen(fd, "r");
	char line[128];
	while (fgets(line, sizeof(line), in) != nullptr) {
		int a = 0, b = 0, c = 0;
		std::string out;
		if (sscanf(line, "T %d %d %d", &a, &b, &c) == 3 && IsInsideMM(a, 0, 4)) {
			Draw(buf.data(), EDGE, EDGE, static_cast<ZoomLevel>(to_underlying(ZoomLevel::Normal) + a), b, c);
			out = EncodePng(buf.data(), EDGE, EDGE);
		} else if (sscanf(line, "H %d %d", &b, &c) == 2) {
			out = DrawHalved(b, c);
		} else if (sscanf(line, "Q %d %d", &b, &c) == 2) {
			out = Query(b, c);
		} else if (line[0] == 'I') {
			out = Info();
		}
		if (!SendAll(fd, out)) break;
	}
	fclose(in);
}

/**
 * Open every file again. A forked process shares the read position of its files with all others,
 * so workers that load graphics at the same time would read from wrong places.
 */
static void ReopenFiles()
{
	std::vector<int> files;
	DIR *dir = opendir("/proc/self/fd");
	if (dir == nullptr) return;
	while (const dirent *e = readdir(dir)) {
		int fd = atoi(e->d_name);
		struct stat st;
		if (fd > 2 && fstat(fd, &st) == 0 && S_ISREG(st.st_mode)) files.push_back(fd);
	}
	closedir(dir);
	for (int fd : files) {
		int own = open(fmt::format("/proc/self/fd/{}", fd).c_str(), O_RDONLY | O_CLOEXEC);
		if (own < 0) _exit(5);
		lseek(own, lseek(fd, 0, SEEK_CUR), SEEK_SET);
		dup3(own, fd, O_CLOEXEC);
		close(own);
	}
}

/** Start a process that answers requests. It shares the memory of the loaded game. */
static void StartWorker(int listener)
{
	if (fork() != 0) return;
	prctl(PR_SET_PDEATHSIG, SIGKILL);
	setpriority(PRIO_PROCESS, 0, 15);
	close(0);
	ReopenFiles();
	for (;;) {
		int fd = accept(listener, nullptr, nullptr);
		if (fd < 0) _exit(0);
		Serve(fd);
	}
}

/**
 * Serve pictures of the loaded game on a local socket until standard input is closed.
 * The game itself stands still, so all pictures belong together.
 */
void RunTileServer(const char *path, int workers)
{
	GameLoop(); // performs the pending load of the saved game
	if (_game_mode != GameMode::Normal) {
		fmt::print(stderr, "the saved game could not be loaded\n");
		_exit(3);
	}
	_local_company = COMPANY_SPECTATOR;
	_display_opt = {DisplayOption::FullAnimation, DisplayOption::FullDetail};
	GfxInitPalettes();

	signal(SIGPIPE, SIG_IGN);
	int listener = socket(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0);
	sockaddr_un addr{};
	addr.sun_family = AF_UNIX;
	std::string_view p = path;
	if (p.size() >= sizeof(addr.sun_path)) _exit(4);
	std::ranges::copy(p, addr.sun_path);
	if (bind(listener, reinterpret_cast<sockaddr *>(&addr), sizeof(addr)) != 0 || listen(listener, 64) != 0) _exit(4);

	for (int i = 0; i < workers; i++) StartWorker(listener);
	fmt::print("ready\n");
	fflush(stdout);
	for (;;) {
		pollfd in{.fd = 0, .events = POLLIN, .revents = 0};
		char c;
		if (poll(&in, 1, 200) > 0 && read(0, &c, 1) <= 0) break;
		/* Replace a worker that has crashed. */
		while (waitpid(-1, nullptr, WNOHANG) > 0) StartWorker(listener);
	}
	unlink(path);
	_exit(0);
}
