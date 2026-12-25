/* Game script of OpenTTDAdmin: carries out company changes requested on the web. */
class OpenTTDAdminInfo extends GSInfo {
	function GetAuthor()      { return "OpenTTDAdmin"; }
	function GetName()        { return "OpenTTDAdmin"; }
	function GetDescription() { return "Lets the OpenTTDAdmin web interface edit companies. It changes nothing on its own."; }
	function GetVersion()     { return 1; }
	function GetDate()        { return "2026-12-25"; }
	function CreateInstance() { return "OpenTTDAdmin"; }
	function GetShortName()   { return "OTAD"; }
	function GetAPIVersion()  { return "16"; }
	function GetSettings()    { }
}
RegisterGS(OpenTTDAdminInfo());
