package service

// OperData contains the PLMN names used by the device status page.
// MCC/MNC assignments are based on ITU E.212 data. MVNO labels are included
// only where the SIM's IMSI identifies that service in practice.
var OperData = map[string]string{
	"46000": "中国移动",
	"46001": "中国联通",
	"46002": "中国移动",
	"46003": "中国电信",
	"46004": "中国移动",
	"46005": "中国电信",
	"46006": "中国联通",
	"46007": "中国移动",
	"46008": "中国移动",
	"46011": "中国电信",
	"46015": "中国广电",
	"23410": "O2 UK",
	"23415": "Vodafone UK",
	"23420": "Three UK",
	"23426": "Lycamobile UK",
	"23430": "EE UK",
	"23431": "EE UK",
	"23432": "EE UK",
	"23433": "CTExcel / EE UK",
	"23434": "EE UK",
	"23450": "JT",
	"23455": "Sure Guernsey",
	"23457": "Sky Mobile UK",
	"23458": "Manx Telecom",
	"23486": "EE UK",
	"23501": "EE UK",
	"23502": "EE UK",
	"45403": "3 HK",
	"45404": "3 HK",
	"45419": "PCCW HK",
	"45416": "PCCW HK",
	"45410": "CSL HK",
	"45412": "CMHK",
	"45406": "SmarTone HK",
	"45400": "CSL HK",
}

func operatorNameFromIMSI(imsi string) string {
	for _, plmnLength := range []int{6, 5} {
		if len(imsi) < plmnLength {
			continue
		}
		plmn := imsi[:plmnLength]
		if name, ok := OperData[plmn]; ok {
			return name
		}
	}

	if len(imsi) >= 5 {
		return imsi[:5]
	}
	return ""
}
