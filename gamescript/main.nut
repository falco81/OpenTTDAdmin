/*
 * Requests arrive from the admin port as {id, op, company, ...}. Every request is
 * answered with {id, end = true, error}; lists come before that as {id, rows}.
 */
function min(a, b) { return a < b ? a : b; }

/* Tells the web interface what this script can do. 2: messages with styles. */
const SCRIPT_VERSION = 2;

class OpenTTDAdmin extends GSController {
	requests = null; ///< Requests that wait for their turn.
	windows = 0;     ///< Number of the last window shown to a player.
	jobs = null;     ///< Slow work on many vehicles, done one vehicle at a time.

	constructor() {
		this.requests = [];
		this.jobs = [];
	}

	function Save() { return {}; }
	function Load(version, data) {}

	function Start() {
		GSAdmin.Send({ hello = 1, version = SCRIPT_VERSION });
		while (true) {
			this.ReadEvents();
			if (this.requests.len() > 0) {
				local r = this.requests.remove(0);
				local error = null;
				try {
					error = this.Handle(r);
				} catch (e) {
					error = "script: " + e;
				}
				GSAdmin.Send({ id = r.id, end = true, error = error, version = SCRIPT_VERSION });
			} else if (this.jobs.len() > 0) {
				this.WorkOnJob();
			} else {
				this.Sleep(1);
			}
		}
	}

	function ReadEvents() {
		while (GSEventController.IsEventWaiting()) {
			local e = GSEventController.GetNextEvent();
			if (e.GetEventType() != GSEvent.ET_ADMIN_PORT) continue;
			local r = GSEventAdminPort.Convert(e).GetObject();
			if (r != null && "id" in r && "op" in r) this.requests.append(r);
		}
	}

	/**
	 * Shows a text with styles. Its pieces are pairs of a style (STR_T.. in the language file) and a text.
	 * It goes to the windows of some players, or as a newspaper to one company or to everyone.
	 */
	function Message(r) {
		while (r.pieces.len() % 3 != 0) r.pieces.append([0, ""]);
		local text = GSText(GSText["STR_M" + r.pieces.len() / 3]);
		for (local i = 0; i < r.pieces.len(); i += 3) {
			local group = GSText(GSText.STR_G);
			for (local j = i; j < i + 3; j++) group.AddParam(GSText(GSText["STR_T" + r.pieces[j][0]], r.pieces[j][1]));
			text.AddParam(group);
		}
		if ("clients" in r) {
			local error = null;
			foreach (c in r.clients) {
				this.windows = (this.windows + 1) % 65536;
				if (GSClient.ResolveClientID(c) == GSClient.CLIENT_INVALID) continue; // left in the meantime
				local e = this.Check(GSGoal.QuestionClient(this.windows, c, text, GSGoal.QT_INFORMATION, GSGoal.BUTTON_CLOSE));
				if (e != null) error = e;
			}
			return error;
		}
		local company = r.company == 0 ? GSCompany.COMPANY_INVALID : r.company - 1;
		return this.Check(GSNews.Create(GSNews.NT_GENERAL, text, company, GSNews.NR_NONE, 0));
	}

	/** Result of a game command: null or the reason of the refusal. */
	function Check(ok) { return ok ? null : GSError.GetLastErrorString(); }

	function Handle(r) {
		if (r.op == "ping") return null;
		if (r.op == "message") return this.Message(r);
		if (r.op.len() > 6 && r.op.slice(0, 6) == "world_") return this.World(r, r.op.slice(6));
		local company = r.company - 1;
		if (GSCompany.ResolveCompanyID(company) == GSCompany.COMPANY_INVALID) return "no_company";

		// These two are only allowed outside of the company.
		if (r.op == "max_loan") {
			if (r.value < 0) return this.Check(GSCompany.ResetMaxLoanAmountForCompany(company));
			return this.Check(GSCompany.SetMaxLoanAmountForCompany(company, r.value));
		}
		if (r.op == "balance") {
			local delta = r.value - GSCompany.GetBankBalance(company);
			if (delta == 0) return null;
			return this.Check(GSCompany.ChangeBankBalance(company, delta, GSCompany.EXPENSES_OTHER, GSMap.TILE_INVALID));
		}

		local mode = GSCompanyMode(company);
		switch (r.op) {
			case "detail": {
				local hq = GSCompany.GetCompanyHQ(company);
				local placed = GSMap.IsValidTile(hq);
				GSAdmin.Send({ id = r.id, rows = [{
					balance = GSCompany.GetBankBalance(company), loan = GSCompany.GetLoanAmount(), max_loan = GSCompany.GetMaxLoanAmount(),
					colour1 = GSCompany.GetPrimaryLiveryColour(GSCompany.LS_DEFAULT), colour2 = GSCompany.GetSecondaryLiveryColour(GSCompany.LS_DEFAULT),
					renew = GSCompany.GetAutoRenewStatus(company), renew_months = GSCompany.GetAutoRenewMonths(company), renew_money = GSCompany.GetAutoRenewMoney(company),
					hq_x = placed ? GSMap.GetTileX(hq) : -1, hq_y = placed ? GSMap.GetTileY(hq) : -1
				}] });
				return null;
			}
			case "name":         return this.Check(GSCompany.SetName(r.value));
			case "manager":      return this.Check(GSCompany.SetPresidentName(r.value));
			case "loan":         return this.Check(GSCompany.SetLoanAmount(r.value));
			case "colour1":      return this.Check(GSCompany.SetPrimaryLiveryColour(GSCompany.LS_DEFAULT, r.value));
			case "colour2":      return this.Check(GSCompany.SetSecondaryLiveryColour(GSCompany.LS_DEFAULT, r.value));
			case "renew":        return this.Check(GSCompany.SetAutoRenewStatus(r.value));
			case "renew_months": return this.Check(GSCompany.SetAutoRenewMonths(r.value));
			case "renew_money":  return this.Check(GSCompany.SetAutoRenewMoney(r.value));
			case "vehicles":     return this.SendVehicles(r, company);
			case "vehicle": {
				// Not returned directly: a tail call would end the company mode first.
				local error = this.ChangeVehicle(r.vehicle, r.action, "value" in r ? r.value : null, company);
				return error;
			}
			case "all_vehicles": {
				local list = [];
				foreach (v, _ in GSVehicleList()) if (GSVehicle.GetOwner(v) == company) list.append(v);
				if (list.len() > 0) this.jobs.append({ company = company, action = r.action, list = list });
				return null;
			}
		}
		return "unknown_request";
	}

	/** Send the rows in small groups; make(id) returns one row. */
	function SendList(id, list, make) {
		local rows = [];
		foreach (item, _ in list) {
			local row = make(item);
			if (row == null) continue;
			rows.append(row);
			if (rows.len() == 6) {
				this.SendRows(id, rows);
				rows = [];
			}
		}
		if (rows.len() > 0) this.SendRows(id, rows);
	}

	/** Do something that only companies can do and give the company its money back. */
	function AsCompany(company, action) {
		if (GSCompany.ResolveCompanyID(company) == GSCompany.COMPANY_INVALID) {
			company = GSCompany.COMPANY_INVALID;
			local most = 0;
			for (local c = GSCompany.COMPANY_FIRST; c <= GSCompany.COMPANY_LAST; c++) {
				if (GSCompany.ResolveCompanyID(c) == GSCompany.COMPANY_INVALID) continue;
				local money = GSCompany.GetBankBalance(c);
				if (company != GSCompany.COMPANY_INVALID && money <= most) continue;
				company = c;
				most = money;
			}
			if (company == GSCompany.COMPANY_INVALID) return "needs_company";
		}
		local error = null;
		local costs = 0;
		{
			local mode = GSCompanyMode(company);
			local account = GSAccounting();
			error = action();
			costs = account.GetCosts();
		}
		if (costs != 0) GSCompany.ChangeBankBalance(company, costs, GSCompany.EXPENSES_CONSTRUCTION, GSMap.TILE_INVALID);
		return error;
	}

	function World(r, op) {
		local self = this;
		switch (op) {
			case "towns":
				this.SendList(r.id, GSTownList(), function(t) {
					local at = GSTown.GetLocation(t);
					return { i = t, n = GSTown.GetName(t), p = GSTown.GetPopulation(t), h = GSTown.GetHouseCount(t), c = GSTown.IsCity(t), g = GSTown.GetGrowthRate(t), x = GSMap.GetTileX(at), y = GSMap.GetTileY(at) };
				});
				return null;
			case "industries":
				this.SendList(r.id, GSIndustryList(), function(i) {
					local at = GSIndustry.GetLocation(i);
					local made = [];
					foreach (c, _ in GSCargoList_IndustryProducing(i)) made.append([GSCargo.GetName(c), GSIndustry.GetLastMonthProduction(i, c), GSIndustry.GetLastMonthTransportedPercentage(i, c)]);
					return { i = i, n = GSIndustry.GetName(i), l = GSIndustry.GetProductionLevel(i), f = GSIndustry.GetControlFlags(i), m = made, x = GSMap.GetTileX(at), y = GSMap.GetTileY(at) };
				});
				return null;
			case "stations":
				this.SendList(r.id, GSStationList(GSStation.STATION_ANY), function(s) {
					local at = GSBaseStation.GetLocation(s);
					local kinds = 0;
					foreach (bit, kind in [GSStation.STATION_TRAIN, GSStation.STATION_TRUCK_STOP, GSStation.STATION_BUS_STOP, GSStation.STATION_AIRPORT, GSStation.STATION_DOCK]) if (GSStation.HasStationType(s, kind)) kinds = kinds | (1 << bit);
					return { i = s, n = GSBaseStation.GetName(s), o = GSBaseStation.GetOwner(s) + 1, k = kinds, x = GSMap.GetTileX(at), y = GSMap.GetTileY(at) };
				});
				return null;
			case "signs":
				this.SendList(r.id, GSSignList(), function(s) {
					local at = GSSign.GetLocation(s);
					return { i = s, n = GSSign.GetName(s), x = GSMap.GetTileX(at), y = GSMap.GetTileY(at) };
				});
				return null;
			case "industry_types":
				this.SendList(r.id, GSIndustryTypeList(), function(t) {
					if (!GSIndustryType.CanBuildIndustry(t)) return null;
					return { i = t, n = GSIndustryType.GetName(t) };
				});
				return null;

			case "town_name":   return this.Check(GSTown.SetName(r.item, r.value));
			case "town_expand": return this.Check(GSTown.ExpandTown(r.item, r.value));
			case "town_growth": return this.Check(GSTown.SetGrowthRate(r.item, r.value < 0 ? GSTown.TOWN_GROWTH_NORMAL : r.value == 0 ? GSTown.TOWN_GROWTH_NONE : r.value));
			case "town_rating": return this.Check(GSTown.ChangeRating(r.item, r.company - 1, r.value));
			case "town_action":
				return this.AsCompany(r.company - 1, function():(self, r) {
					if (!GSTown.IsActionAvailable(r.item, r.value)) return "not_available";
					return self.Check(GSTown.PerformTownAction(r.item, r.value));
				});
			case "town_found":
				return this.Check(GSTown.FoundTown(this.Tile(r), r.size, r.city, GSTown.ROAD_LAYOUT_BETTER_ROADS, r.value == "" ? null : r.value));

			case "industry_level": return this.Check(GSIndustry.SetProductionLevel(r.item, r.value, false, null));
			case "industry_flags": return this.Check(GSIndustry.SetControlFlags(r.item, r.value));
			case "industry_build": return this.Check(GSIndustryType.BuildIndustry(r.item, this.Tile(r)));

			case "station_name": {
				local owner = GSBaseStation.GetOwner(r.item);
				if (GSCompany.ResolveCompanyID(owner) == GSCompany.COMPANY_INVALID) return "no_company";
				local mode = GSCompanyMode(owner);
				return this.Check(GSBaseStation.SetName(r.item, r.value));
			}
			case "sign_add":    return this.Check(GSSign.IsValidSign(GSSign.BuildSign(this.Tile(r), r.value)));
			case "sign_name":   return this.Check(GSSign.SetName(r.item, r.value));
			case "sign_remove": return this.Check(GSSign.RemoveSign(r.item));
			case "news":        return this.Check(GSNews.Create(GSNews.NT_GENERAL, r.value, GSCompany.COMPANY_INVALID, GSNews.NR_NONE, 0));

			case "raise":
			case "lower": {
				local tile = this.Tile(r);
				if (!GSMap.IsValidTile(tile)) return "bad_tile";
				local corners = GSTile.SLOPE_N | GSTile.SLOPE_E | GSTile.SLOPE_S | GSTile.SLOPE_W;
				return this.AsCompany(-1, function():(self, tile, corners, op) {
					return self.Check(op == "raise" ? GSTile.RaiseTile(tile, corners) : GSTile.LowerTile(tile, corners));
				});
			}
			case "level": {
				local a = this.Tile(r);
				local b = GSMap.GetTileIndex(r.x2, r.y2);
				if (!GSMap.IsValidTile(a) || !GSMap.IsValidTile(b)) return "bad_tile";
				return this.AsCompany(-1, function():(self, a, b) { return self.Check(GSTile.LevelTiles(a, b)); });
			}
			case "trees": {
				local a = this.Tile(r);
				if (!GSMap.IsValidTile(a) || !GSMap.IsValidTile(GSMap.GetTileIndex(r.x2, r.y2))) return "bad_tile";
				local w = r.x2 - r.x + 1;
				local h = r.y2 - r.y + 1;
				return this.AsCompany(-1, function():(self, a, w, h) {
					for (local x = 0; x < w; x += 20) {
						for (local y = 0; y < h; y += 20) {
							GSTile.PlantTreeRectangle(a + GSMap.GetTileIndex(x, y), min(20, w - x), min(20, h - y));
						}
					}
					return null;
				});
			}
			case "clear": {
				local failed = 0;
				local last = null;
				for (local x = r.x; x <= r.x2; x++) {
					for (local y = r.y; y <= r.y2; y++) {
						local error = this.Clear(GSMap.GetTileIndex(x, y));
						if (error == null) continue;
						failed++;
						last = error;
					}
				}
				return failed == (r.x2 - r.x + 1) * (r.y2 - r.y + 1) ? last : null;
			}
		}
		return "unknown_request";
	}

	function Tile(r) { return GSMap.GetTileIndex(r.x, r.y); }

	/** What belongs to a company can only be removed in its name. */
	function Clear(tile) {
		if (!GSMap.IsValidTile(tile)) return "bad_tile";
		local owner = GSTile.GetOwner(tile);
		if (GSCompany.ResolveCompanyID(owner) != GSCompany.COMPANY_INVALID) {
			local self = this;
			return this.AsCompany(owner, function():(self, tile) { return self.Check(GSTile.DemolishTile(tile)); });
		}
		return this.Check(GSTile.DemolishTile(tile));
	}

	function SendVehicles(r, company) {
		local rows = [];
		foreach (v, _ in GSVehicleList()) {
			if (GSVehicle.GetOwner(v) != company || !GSVehicle.IsPrimaryVehicle(v)) continue;
			local tile = GSVehicle.GetLocation(v);
			rows.append({
				i = v, n = GSVehicle.GetName(v), t = GSVehicle.GetVehicleType(v), s = GSVehicle.GetState(v),
				a = GSVehicle.GetAge(v), m = GSVehicle.GetMaxAge(v), p = GSVehicle.GetProfitThisYear(v), q = GSVehicle.GetProfitLastYear(v),
				v = GSVehicle.GetCurrentValue(v), r = GSVehicle.GetReliability(v), x = GSMap.GetTileX(tile), y = GSMap.GetTileY(tile)
			});
			if (rows.len() == 6) {
				this.SendRows(r.id, rows);
				rows = [];
			}
		}
		if (rows.len() > 0) this.SendRows(r.id, rows);
		return null;
	}

	/** One message is limited to 1450 bytes, long names may need smaller ones. */
	function SendRows(id, rows) {
		if (GSAdmin.Send({ id = id, rows = rows }) || rows.len() == 1) return;
		foreach (row in rows) GSAdmin.Send({ id = id, rows = [row] });
	}

	function ChangeVehicle(v, action, value, company) {
		if (!GSVehicle.IsPrimaryVehicle(v) || GSVehicle.GetOwner(v) != company) return "no_vehicle";
		local state = GSVehicle.GetState(v);
		local stopped = state == GSVehicle.VS_STOPPED || state == GSVehicle.VS_IN_DEPOT;
		switch (action) {
			case "start": return stopped ? this.Check(GSVehicle.StartStopVehicle(v)) : null;
			case "stop":  return stopped ? null : this.Check(GSVehicle.StartStopVehicle(v));
			case "depot": return GSVehicle.IsInDepot(v) ? null : this.Check(GSVehicle.SendVehicleToDepot(v));
			case "sell":  return GSVehicle.IsStoppedInDepot(v) ? this.Check(GSVehicle.SellVehicle(v)) : "not_in_depot";
			case "name":  return this.Check(GSVehicle.SetName(v, value));
		}
		return "unknown_request";
	}

	function WorkOnJob() {
		local job = this.jobs[0];
		local v = job.list.pop();
		if (job.list.len() == 0) this.jobs.remove(0);
		if (GSCompany.ResolveCompanyID(job.company) == GSCompany.COMPANY_INVALID) return;
		local mode = GSCompanyMode(job.company);
		if (GSVehicle.IsValidVehicle(v)) this.ChangeVehicle(v, job.action, null, job.company);
	}
}
