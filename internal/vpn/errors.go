package vpn

import "fmt"

// RasErrorInfo provides a Korean message and actionable troubleshooting hint for a Windows RAS error code.
type RasErrorInfo struct {
	Code    uint32 `json:"code"`
	Summary string `json:"summary"`
	Hint    string `json:"hint"`
}

// ExplainRasError translates common Windows L2TP/IPsec RAS error codes into helpful Korean guidance.
func ExplainRasError(code uint32, osMessage string) RasErrorInfo {
	info := RasErrorInfo{
		Code:    code,
		Summary: osMessage,
	}

	switch code {
	case 619:
		info.Summary = "원격 서버에 연결할 수 없습니다 (오류 619)"
		info.Hint = "방화벽에서 UDP 500, 4500, 1701 포트가 차단되었거나, 동일 공유기 내 다중 L2TP 세션 충돌일 수 있습니다."
	case 623:
		info.Summary = "VPN 프로필 항목을 찾을 수 없습니다 (오류 623)"
		info.Hint = "Windows VPN 프로필을 다시 생성합니다. 다시 연결을 시도해주세요."
	case 628:
		info.Summary = "연결 완료 전 원격 컴퓨터에 의해 연결이 종료되었습니다 (오류 628)"
		info.Hint = "서버의 인증 방식(MSChapv2/PAP/CHAP) 또는 암호화 수준(Optional/Required)을 확인해주세요."
	case 629:
		info.Summary = "원격 컴퓨터에 의해 연결이 종료되었습니다 (오류 629)"
		info.Hint = "서버 설정 또는 네트워크 상태를 확인해주세요."
	case 691:
		info.Summary = "사용자 이름 또는 비밀번호가 올바르지 않습니다 (오류 691)"
		info.Hint = "계정 정보(Username/Password)와 인증 프로토콜(MSChapv2 / CHAP / PAP)이 서버 설정과 일치하는지 확인해주세요."
	case 720:
		info.Summary = "PPP 제어 프로토콜 협상에 실패했습니다 (오류 720)"
		info.Hint = "장치 관리자 > 네트워크 어댑터의 'WAN Miniport (IP/L2TP)' 드라이버 또는 서버 IP 풀 고갈을 확인해주세요."
	case 789:
		info.Summary = "L2TP/IPsec 보안 계층 협상에 실패했습니다 (오류 789)"
		info.Hint = "1) 사전 공유 키(PSK)가 정확한지 확인하세요. 2) NAT 환경이라면 상단 '시스템 진단'에서 NAT-T(AssumeUDPEncapsulationContextOnSendRule=2)를 활성화하고 재부팅하세요."
	case 800:
		info.Summary = "VPN 서버에 연결할 수 없습니다 (오류 800)"
		info.Hint = "서버 주소(IP/도메인)와 인터넷 연결 상태를 확인해주세요."
	case 809:
		info.Summary = "VPN 서버가 응답하지 않습니다 (오류 809)"
		info.Hint = "NAT 뒤 L2TP 서버 연결 시 Windows 기본 정책으로 차단되는 경우가 많습니다. 상단 '시스템 진단'에서 NAT-T 설정을 활성화(값=2) 후 PC를 재부팅하고, UDP 500/4500/1701 포트를 확인하세요."
	case 812:
		info.Summary = "원격 액세스 서버 정책으로 인해 연결이 거부되었습니다 (오류 812)"
		info.Hint = "서버 측 인증 방식(MSChapv2/CHAP/PAP) 또는 암호화 정책을 확인해주세요."
	case 868:
		info.Summary = "원격 서버 도메인 이름을 확인할 수 없습니다 (오류 868)"
		info.Hint = "서버 주소 오타나 DNS 상태를 확인해주세요."
	default:
		if info.Summary == "" {
			info.Summary = fmt.Sprintf("VPN 연결 오류 (코드 %d)", code)
		}
		info.Hint = "서버 주소, PSK, 계정 정보 및 시스템 진단의 Windows L2TP 서비스 상태를 확인해주세요."
	}
	return info
}

// RasStateLabel returns a readable Korean label for a RASCONNSTATE value.
func RasStateLabel(state uint32) string {
	switch state {
	case 0:
		return "포트 여는 중..."
	case 1:
		return "포트 열림"
	case 2:
		return "L2TP 장치 연결 중..."
	case 3:
		return "장치 연결됨"
	case 4:
		return "모든 장치 연결됨"
	case 5:
		return "IPsec/L2TP 보안 협상 및 인증 중..."
	case 6:
		return "인증 알림 처리 중..."
	case 7:
		return "재인증 시도 중..."
	case 8:
		return "콜백 협상 중..."
	case 9:
		return "비밀번호 변경 중..."
	case 10:
		return "IP 및 네트워크 설정 할당 중..."
	case 11:
		return "링크 속도 계산 중..."
	case 12:
		return "인증 확인됨"
	case 13:
		return "재인증 확인됨"
	case 14:
		return "인증 완료"
	case 15:
		return "콜백 대기 중..."
	case 16:
		return "모뎀 대기 중..."
	case 17:
		return "연결 대기 중..."
	case 18:
		return "IP 할당 및 라우팅 적용 중..."
	case 19:
		return "서브 엔트리 연결 중..."
	case 20:
		return "서브 엔트리 연결됨"
	case 21:
		return "서브 엔트리 연결 해제됨"
	case 22:
		return "인증 확장(EAP) 처리 중..."
	case 23:
		return "서브 엔트리 연결 확인됨"
	case 24:
		return "네트워크 설정 적용 중..."
	case 25:
		return "보안 터널 준비 중..."
	case 0x1000:
		return "대화형 인증 대기 중"
	case 0x1001:
		return "인증 재시도 대기 중"
	case 0x1002:
		return "콜백 설정 대기 중"
	case 0x1003:
		return "비밀번호 만료"
	case 0x2000:
		return "연결됨"
	case 0x2001:
		return "연결 해제됨"
	default:
		return fmt.Sprintf("상태 코드 %d", state)
	}
}
